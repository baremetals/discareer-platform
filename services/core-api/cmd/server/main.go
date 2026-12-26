package main

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"

	firebaseadapter "discareer.co.uk/core-api/internal/adapters/firebase"
	grpcadapter "discareer.co.uk/core-api/internal/adapters/grpc"
	httpadapter "discareer.co.uk/core-api/internal/adapters/http"
	"discareer.co.uk/core-api/internal/adapters/postgres"
	redisadapter "discareer.co.uk/core-api/internal/adapters/redis"
	"discareer.co.uk/core-api/internal/application"
	corev1 "discareer.co.uk/proto/discareer/core/v1"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	startupCtx, cancelStartup := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelStartup()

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

	tokenIssuer, err := firebaseadapter.NewTokenIssuer(
		startupCtx,
		os.Getenv("FIREBASE_ADMIN_KEY_JSON"),
		os.Getenv("FIREBASE_WEB_API_KEY"),
	)
	if err != nil {
		logger.Error("failed to init firebase token issuer", "err", err)
		os.Exit(1)
	}

	authSvc := application.NewAuthService(repo, otpStore, tokenIssuer)

	grpcLis, err := net.Listen("tcp", ":50051")
	if err != nil {
		logger.Error("failed to listen on grpc port", "err", err)
		os.Exit(1)
	}
	grpcServer := grpc.NewServer()
	corev1.RegisterUserServiceServer(grpcServer, grpcadapter.NewUserServer(repo))
	reflection.Register(grpcServer)

	go func() {
		logger.Info("core-api gRPC listening", "addr", ":50051")
		if err := grpcServer.Serve(grpcLis); err != nil {
			logger.Error("gRPC server error", "err", err)
		}
	}()

	mux := http.NewServeMux()
	httpadapter.NewUserHandler(repo).RegisterRoutes(mux)
	httpadapter.NewAuthHandler(authSvc).RegisterRoutes(mux)
	httpServer := &http.Server{
		Addr:              ":8000",
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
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
	grpcServer.GracefulStop()
}