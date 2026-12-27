package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"

	firebaseadapter "discareer.co.uk/core-api/internal/adapters/firebase"
	grpcadapter "discareer.co.uk/core-api/internal/adapters/grpc"
	httpadapter "discareer.co.uk/core-api/internal/adapters/http"
	"discareer.co.uk/core-api/internal/adapters/postgres"
	rabbitmqadapter "discareer.co.uk/core-api/internal/adapters/rabbitmq"
	redisadapter "discareer.co.uk/core-api/internal/adapters/redis"
	"discareer.co.uk/core-api/internal/application"
	"discareer.co.uk/core-api/internal/ports"
	"discareer.co.uk/observability"
	corev1 "discareer.co.uk/proto/discareer/core/v1"
)

type eventBus interface {
	ports.EventPublisher
	Ping(ctx context.Context) error
	Close() error
}

func initEventBus() (eventBus, error) {
	provider := strings.ToLower(strings.TrimSpace(os.Getenv("EVENT_BUS_PROVIDER")))
	if provider == "" {
		provider = "rabbitmq"
	}
	switch provider {
	case "rabbitmq":
		return rabbitmqadapter.NewPublisher(os.Getenv("RABBITMQ_URL"))
	default:
		return nil, fmt.Errorf("unsupported EVENT_BUS_PROVIDER %q (supported: rabbitmq)", provider)
	}
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	startupCtx, cancelStartup := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelStartup()

	shutdownOtel, err := observability.Init(startupCtx, "core-api")
	if err != nil {
		logger.Error("failed to init observability", "err", err)
		os.Exit(1)
	}

	repo, err := postgres.NewUserRepo(startupCtx, os.Getenv("DATABASE_URL"))
	if err != nil {
		logger.Error("failed to connect to postgres", "err", err)
		os.Exit(1)
	}
	defer repo.Close()

	otpStore, err := redisadapter.NewOTPStore(os.Getenv("REDIS_URL"))
	if err != nil {
		logger.Error("failed to init redis otp store", "err", err)
		os.Exit(1)
	}
	defer otpStore.Close()

	domainURL := os.Getenv("DISCAREER_DOMAIN_URL")
	identityProvider, err := firebaseadapter.NewIdentityProvider(
		startupCtx,
		os.Getenv("FIREBASE_ADMIN_KEY_JSON"),
		os.Getenv("FIREBASE_WEB_API_KEY"),
		domainURL,
	)
	if err != nil {
		logger.Error("failed to init firebase identity provider", "err", err)
		os.Exit(1)
	}

	bus, err := initEventBus()
	if err != nil {
		logger.Error("failed to connect to event bus", "err", err)
		os.Exit(1)
	}
	defer bus.Close()

	logDevOTP := os.Getenv("LOG_DEV_OTP") == "true"
	enableDevToken := os.Getenv("ENABLE_DEV_TOKEN") == "true"
	authSvc := application.NewAuthService(repo, otpStore, identityProvider, bus, domainURL, logDevOTP)

	grpcLis, err := net.Listen("tcp", ":50051")
	if err != nil {
		logger.Error("failed to listen on grpc port", "err", err)
		os.Exit(1)
	}
	grpcServer := grpc.NewServer(observability.GRPCServerOptions("core-api")...)
	corev1.RegisterUserServiceServer(grpcServer, grpcadapter.NewUserServer(repo))
	if os.Getenv("ENABLE_GRPC_REFLECTION") == "true" {
		reflection.Register(grpcServer)
	}

	go func() {
		logger.Info("core-api gRPC listening", "addr", ":50051")
		if err := grpcServer.Serve(grpcLis); err != nil {
			logger.Error("gRPC server error", "err", err)
		}
	}()

	mux := http.NewServeMux()
	httpadapter.NewHealthHandler(
		"core-api",
		httpadapter.DependencyCheck{Name: "postgres", Ping: repo.Ping},
		httpadapter.DependencyCheck{Name: "redis", Ping: otpStore.Ping},
		httpadapter.DependencyCheck{Name: "event_bus", Ping: bus.Ping},
	).RegisterRoutes(mux)
	httpadapter.NewUserHandler(repo).RegisterRoutes(mux)
	httpadapter.NewAuthHandler(authSvc, enableDevToken).RegisterRoutes(mux)

	httpServer := &http.Server{
		Addr:              ":8000",
		Handler:           observability.HTTPMiddleware("core-api", mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		logger.Info("core-api HTTP listening", "addr", ":8000")
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("HTTP server error", "err", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	logger.Info("shutting down core-api gracefully")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(ctx)

	stopped := make(chan struct{})
	go func() {
		grpcServer.GracefulStop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		logger.Warn("forcing gRPC stop after timeout")
		grpcServer.Stop()
	}

	otelCtx, otelCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer otelCancel()
	_ = shutdownOtel(otelCtx)
}
