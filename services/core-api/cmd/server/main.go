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

	"discareer.co.uk/aiclient"
	"discareer.co.uk/cms"
	aiclientadapter "discareer.co.uk/core-api/internal/adapters/aiclient"
	cmsadapter "discareer.co.uk/core-api/internal/adapters/cms"
	"discareer.co.uk/core-api/internal/adapters/entitlement"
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

	otpStore, err := redisadapter.NewOTPStore(os.Getenv("REDIS_URL"))
	if err != nil {
		repo.Close()
		logger.Error("failed to init redis otp store", "err", err)
		os.Exit(1)
	}

	domainURL := os.Getenv("DISCAREER_DOMAIN_URL")
	adminKeyJSON := os.Getenv("FIREBASE_ADMIN_KEY_JSON")
	identityProvider, err := firebaseadapter.NewIdentityProvider(
		startupCtx,
		adminKeyJSON,
		os.Getenv("FIREBASE_WEB_API_KEY"),
		domainURL,
	)
	if err != nil {
		_ = otpStore.Close()
		repo.Close()
		logger.Error("failed to init firebase identity provider", "err", err)
		os.Exit(1)
	}

	var fileStorage ports.FileStorage
	if bucket := strings.TrimSpace(os.Getenv("FIREBASE_STORAGE_BUCKET")); bucket != "" {
		sc, sErr := firebaseadapter.NewStorageClient(startupCtx, adminKeyJSON, bucket)
		if sErr != nil {
			logger.Warn("firebase storage client unavailable; parse-cv-file degraded", "err", sErr)
		} else {
			fileStorage = sc
		}
	}

	var aiClient *aiclient.Client
	var cvAI ports.CVAIProcessor
	if c, aErr := aiclient.New(strings.TrimSpace(os.Getenv("AI_GATEWAY_ADDR"))); aErr != nil {
		logger.Warn("ai-gateway client init failed; AI profile endpoints degraded", "err", aErr)
	} else {
		aiClient = c
		cvAI = aiclientadapter.NewCVAIAdapter(c)
	}

	bus, err := initEventBus()
	if err != nil {
		if aiClient != nil {
			_ = aiClient.Close()
		}
		_ = otpStore.Close()
		repo.Close()
		logger.Error("failed to connect to event bus", "err", err)
		os.Exit(1)
	}

	logDevOTP := os.Getenv("LOG_DEV_OTP") == "true"
	enableDevToken := os.Getenv("ENABLE_DEV_TOKEN") == "true"
	profileRepo := postgres.NewProfileRepo(repo)
	billingTarget := strings.TrimSpace(os.Getenv("BILLING_SERVICE_GRPC_TARGET"))
	if billingTarget == "" {
		billingTarget = "dns:///billing-service-grpc.discareer.svc.cluster.local:50053"
	}
	billingChecker, err := entitlement.NewBillingGRPCChecker(billingTarget, profileRepo)
	if err != nil {
		_ = bus.Close()
		if aiClient != nil {
			_ = aiClient.Close()
		}
		_ = otpStore.Close()
		repo.Close()
		logger.Error("failed to init billing-service gRPC client", "err", err)
		os.Exit(1)
	}
	entitlementChecker := billingChecker

	cmsClient := cms.NewClient(cms.Config{
		ProjectID: os.Getenv("SANITY_PROJECT_ID"),
		Dataset:   os.Getenv("SANITY_DATASET"),
		APIToken:  os.Getenv("SANITY_API_TOKEN"),
	})
	if !cmsClient.IsConfigured() {
		logger.Warn("SANITY_PROJECT_ID is not set; core-api onboarding policies will default to FREE")
	}

	authSvc := application.NewAuthService(repo, otpStore, identityProvider, bus, domainURL, logDevOTP).
		WithOnboardingPolicy(cmsadapter.NewOnboardingProvider(cmsClient))
	userSvc := application.NewUserService(repo, repo, identityProvider, bus, os.Getenv("ADMIN_ALERT_EMAIL"))
	profileSvc := application.NewProfileService(repo, profileRepo, profileRepo, fileStorage, cvAI, entitlementChecker)

	consumerCtx, cancelConsumer := context.WithCancel(context.Background())
	completionConsumer := rabbitmqadapter.NewCompletionConsumer(os.Getenv("RABBITMQ_URL"), userSvc.HandleCompletionEvent)
	completionConsumer.Start(consumerCtx)

	grpcLis, err := net.Listen("tcp", ":50051")
	if err != nil {
		cancelConsumer()
		completionConsumer.Wait()
		_ = bus.Close()
		if aiClient != nil {
			_ = aiClient.Close()
		}
		_ = otpStore.Close()
		repo.Close()
		logger.Error("failed to listen on grpc port", "err", err)
		os.Exit(1)
	}
	grpcServer := grpc.NewServer(observability.GRPCServerOptions("core-api")...)
	corev1.RegisterUserServiceServer(grpcServer, grpcadapter.NewUserServer(repo, profileRepo, profileRepo))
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
		httpadapter.DependencyCheck{Name: "completion_consumer", Ping: completionConsumer.Ping, Optional: true},
	).RegisterRoutes(mux)
	httpadapter.NewUserHandler(userSvc).RegisterRoutes(mux)
	httpadapter.NewAuthHandler(authSvc, enableDevToken).RegisterRoutes(mux)
	httpadapter.NewProfileHandler(profileSvc).RegisterRoutes(mux)
	httpadapter.NewAutofillHandler(profileSvc).RegisterRoutes(mux)

	httpServer := &http.Server{
		Addr:              ":8000",
		Handler:           observability.HTTPMiddleware("core-api", mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      60 * time.Second, // accommodates 45s AI parse/rewrite routes (Plan 005 §2.2)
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
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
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

	// Drain completion consumer strictly before closing Postgres/Redis/RabbitMQ/gRPC clients.
	cancelConsumer()
	consumerDone := make(chan struct{})
	go func() {
		completionConsumer.Wait()
		close(consumerDone)
	}()
	select {
	case <-consumerDone:
	case <-time.After(12 * time.Second):
		logger.Warn("completion consumer drain timed out")
	}

	if billingChecker != nil {
		_ = billingChecker.Close()
	}
	if aiClient != nil {
		_ = aiClient.Close()
	}
	_ = bus.Close()
	_ = otpStore.Close()
	repo.Close()

	otelCtx, otelCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer otelCancel()
	_ = shutdownOtel(otelCtx)
}
