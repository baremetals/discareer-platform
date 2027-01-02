package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	cmsadapter "discareer.co.uk/assessment-service/internal/adapters/cms"
	grpcadapter "discareer.co.uk/assessment-service/internal/adapters/grpc"
	httpadapter "discareer.co.uk/assessment-service/internal/adapters/http"
	"discareer.co.uk/assessment-service/internal/adapters/postgres"
	rabbitmqadapter "discareer.co.uk/assessment-service/internal/adapters/rabbitmq"
	"discareer.co.uk/assessment-service/internal/application"
	"discareer.co.uk/assessment-service/internal/ports"
	"discareer.co.uk/cms"
	"discareer.co.uk/observability"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	startupCtx, cancelStartup := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelStartup()

	shutdownOtel, err := observability.Init(startupCtx, "assessment-service")
	if err != nil {
		logger.Error("failed to init observability", "err", err)
		os.Exit(1)
	}

	dbURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dbURL == "" {
		logger.Error("DATABASE_URL is required")
		os.Exit(1)
	}
	pool, err := postgres.NewPool(startupCtx, dbURL)
	if err != nil {
		logger.Error("failed to init postgres pool", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	coreAddr := strings.TrimSpace(os.Getenv("CORE_API_GRPC_ADDR"))
	if coreAddr == "" {
		coreAddr = "dns:///core-api-grpc.discareer.svc.cluster.local:50051"
	}
	userClient, err := grpcadapter.NewUserClient(coreAddr)
	if err != nil {
		logger.Error("failed to init core-api gRPC client", "err", err)
		os.Exit(1)
	}
	defer userClient.Close()

	cmsClient := cms.NewClient(cms.Config{
		ProjectID:  os.Getenv("SANITY_PROJECT_ID"),
		Dataset:    os.Getenv("SANITY_DATASET"),
		APIVersion: os.Getenv("SANITY_API_VERSION"),
		APIToken:   os.Getenv("SANITY_API_TOKEN"),
	})
	contentProvider := cmsadapter.NewSanityAssessmentContentProvider(cmsClient)

	var (
		eventPub ports.EventPublisher
		rmqPub   *rabbitmqadapter.Publisher
	)
	healthChecks := []httpadapter.DependencyCheck{
		{Name: "postgres", Ping: pool.Ping},
	}
	if rmqURL := strings.TrimSpace(os.Getenv("RABBITMQ_URL")); rmqURL != "" {
		rmqPub = rabbitmqadapter.NewPublisher(rmqURL)
		eventPub = rmqPub
		healthChecks = append(healthChecks, httpadapter.DependencyCheck{
			Name:     "rabbitmq",
			Ping:     rmqPub.Ping,
			Optional: true,
		})
		defer func() { _ = rmqPub.Close() }()
	} else {
		logger.Warn("RABBITMQ_URL not set; assessment post-commit events disabled")
	}

	repo := postgres.NewAssessmentRepo(pool)
	svc := application.NewAssessmentService(repo, contentProvider, userClient, eventPub)

	mux := http.NewServeMux()
	// Note: core-api gRPC is intentionally NOT on /readyz (lazy client + avoids cascading restarts).
	httpadapter.NewHealthHandler("assessment-service", healthChecks...).RegisterRoutes(mux)
	httpadapter.NewAssessmentHandler(svc).RegisterRoutes(mux)

	httpServer := &http.Server{
		Addr:              ":8006",
		Handler:           observability.HTTPMiddleware("assessment-service", mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		logger.Info("assessment-service HTTP server listening", "addr", ":8006")
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("HTTP server error", "err", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	logger.Info("shutting down assessment-service gracefully")
	httpCtx, httpCancel := context.WithTimeout(context.Background(), 11*time.Second)
	defer httpCancel()
	if err := httpServer.Shutdown(httpCtx); err != nil {
		logger.Warn("HTTP shutdown timed out", "err", err)
	}

	otelCtx, otelCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer otelCancel()
	_ = shutdownOtel(otelCtx)
}
