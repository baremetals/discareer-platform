package main

import (
	"context"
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

	cmsadapter "discareer.co.uk/billing-service/internal/adapters/cms"
	grpcadapter "discareer.co.uk/billing-service/internal/adapters/grpc"
	httpadapter "discareer.co.uk/billing-service/internal/adapters/http"
	"discareer.co.uk/billing-service/internal/adapters/postgres"
	stripeadapter "discareer.co.uk/billing-service/internal/adapters/stripe"
	"discareer.co.uk/billing-service/internal/application"
	"discareer.co.uk/cms"
	"discareer.co.uk/observability"
	billingv1 "discareer.co.uk/proto/discareer/billing/v1"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	startupCtx, cancelStartup := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelStartup()

	shutdownOtel, err := observability.Init(startupCtx, "billing-service")
	if err != nil {
		logger.Error("failed to init observability", "err", err)
		os.Exit(1)
	}

	subRepo, err := postgres.NewSubscriptionRepo(startupCtx, os.Getenv("DATABASE_URL"))
	if err != nil {
		logger.Error("failed to connect to postgres", "err", err)
		os.Exit(1)
	}
	defer subRepo.Close()

	coreTarget := strings.TrimSpace(os.Getenv("CORE_API_GRPC_TARGET"))
	if coreTarget == "" {
		coreTarget = "dns:///core-api-grpc.discareer.svc.cluster.local:50051"
	}

	userClient, err := grpcadapter.NewUserClient(coreTarget)
	if err != nil {
		logger.Error("failed to initialize core-api gRPC client", "err", err)
		os.Exit(1)
	}
	defer userClient.Close()

	stripeClient := stripeadapter.NewClient(stripeadapter.Config{
		SecretKey:        os.Getenv("STRIPE_SECRET_KEY"),
		MonthlyProductID: os.Getenv("STRIPE_PRODUCT_ID_MONTHLY"),
		AnnualProductID:  os.Getenv("STRIPE_PRODUCT_ID_ANNUAL"),
	})
	if !stripeClient.IsConfigured() {
		logger.Warn("STRIPE_SECRET_KEY is not set; Stripe checkout/portal/invoice endpoints will run in degraded mode")
	}

	cmsClient := cms.NewClient(cms.Config{
		ProjectID: os.Getenv("SANITY_PROJECT_ID"),
		Dataset:   os.Getenv("SANITY_DATASET"),
		APIToken:  os.Getenv("SANITY_API_TOKEN"),
	})
	if !cmsClient.IsConfigured() {
		logger.Warn("SANITY_PROJECT_ID is not set; billing-service will use fallback TIER_CONFIG defaults")
	}

	billingSvc := application.NewBillingService(
		subRepo,
		userClient,
		stripeClient,
		nil, // unmigrated application_hub/ai_chat_messages default cleanly until 008/009
		os.Getenv("DISCAREER_DOMAIN_URL"),
	).WithCMSConfig(cmsadapter.NewSanityProvider(cmsClient))

	grpcAddr := strings.TrimSpace(os.Getenv("GRPC_ADDR"))
	if grpcAddr == "" {
		grpcAddr = ":50053"
	}
	grpcLis, err := net.Listen("tcp", grpcAddr)
	if err != nil {
		logger.Error("failed to listen on grpc port", "addr", grpcAddr, "err", err)
		os.Exit(1)
	}
	grpcServer := grpc.NewServer(observability.GRPCServerOptions("billing-service")...)
	billingv1.RegisterBillingServiceServer(grpcServer, grpcadapter.NewBillingServer(billingSvc))
	if os.Getenv("ENABLE_GRPC_REFLECTION") == "true" {
		reflection.Register(grpcServer)
	}

	go func() {
		logger.Info("billing-service gRPC listening", "addr", grpcAddr)
		if err := grpcServer.Serve(grpcLis); err != nil {
			logger.Error("gRPC server error", "err", err)
		}
	}()

	mux := http.NewServeMux()
	httpadapter.NewHealthHandler(
		"billing-service",
		httpadapter.DependencyCheck{Name: "postgres", Ping: subRepo.Ping},
	).RegisterRoutes(mux)
	httpadapter.NewBillingHandler(billingSvc).RegisterRoutes(mux)

	httpServer := &http.Server{
		Addr:              ":8001",
		Handler:           observability.HTTPMiddleware("billing-service", mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      25 * time.Second, // accommodates 15s Stripe checkout/portal/invoice routes
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		logger.Info("billing-service HTTP listening", "addr", ":8001", "core_grpc", coreTarget)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("HTTP server error", "err", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	logger.Info("shutting down billing-service gracefully")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(ctx)

	// Appraisal Finding #7: bounded 5s GracefulStop with forced Stop fallback.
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
