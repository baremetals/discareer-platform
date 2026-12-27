package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	grpcadapter "discareer.co.uk/billing-service/internal/adapters/grpc"
	httpadapter "discareer.co.uk/billing-service/internal/adapters/http"
	"discareer.co.uk/billing-service/internal/adapters/postgres"
	"discareer.co.uk/billing-service/internal/application"
	"discareer.co.uk/observability"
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

	coreTarget := os.Getenv("CORE_API_GRPC_TARGET")
	if coreTarget == "" {
		coreTarget = "dns:///core-api-grpc.discareer.svc.cluster.local:50051"
	}

	userClient, err := grpcadapter.NewUserClient(coreTarget)
	if err != nil {
		logger.Error("failed to initialize core-api gRPC client", "err", err)
		os.Exit(1)
	}
	defer userClient.Close()

	billingSvc := application.NewBillingService(subRepo, userClient)

	mux := http.NewServeMux()
	httpadapter.NewBillingHandler(billingSvc, subRepo.Ping).RegisterRoutes(mux)

	httpServer := &http.Server{
		Addr:              ":8001",
		Handler:           observability.HTTPMiddleware("billing-service", mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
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
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(ctx)

	otelCtx, otelCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer otelCancel()
	_ = shutdownOtel(otelCtx)
}
