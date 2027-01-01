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

	"discareer.co.uk/cms"
	cmsadapter "discareer.co.uk/content-service/internal/adapters/cms"
	grpcadapter "discareer.co.uk/content-service/internal/adapters/grpc"
	httpadapter "discareer.co.uk/content-service/internal/adapters/http"
	"discareer.co.uk/content-service/internal/adapters/postgres"
	"discareer.co.uk/content-service/internal/application"
	"discareer.co.uk/observability"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	startupCtx, cancelStartup := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelStartup()

	shutdownOtel, err := observability.Init(startupCtx, "content-service")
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
	cmsProvider := cmsadapter.NewSanityContentProvider(cmsClient)

	exploreRepo := postgres.NewExploreRepo(pool)
	jobRoleRepo := postgres.NewJobRoleRepo(pool)
	bookmarkRepo := postgres.NewBookmarkRepo(pool)

	exploreSvc := application.NewExploreService(exploreRepo, jobRoleRepo, bookmarkRepo, cmsProvider, userClient)
	bookmarkSvc := application.NewBookmarkService(bookmarkRepo, jobRoleRepo, cmsProvider, userClient)

	mux := http.NewServeMux()
	// Note: core-api gRPC is intentionally NOT on /readyz (lazy client + avoids cascading restarts).
	httpadapter.NewHealthHandler("content-service",
		httpadapter.DependencyCheck{Name: "postgres", Ping: pool.Ping},
	).RegisterRoutes(mux)
	httpadapter.NewExploreHandler(exploreSvc).RegisterRoutes(mux)
	httpadapter.NewBookmarkHandler(bookmarkSvc).RegisterRoutes(mux)

	httpServer := &http.Server{
		Addr:              ":8005",
		Handler:           observability.HTTPMiddleware("content-service", mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      60 * time.Second, // Per-route deadlines bound CRUD (10s) and future AI (45s) routes.
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		logger.Info("content-service HTTP server listening", "addr", ":8005")
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("HTTP server error", "err", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	logger.Info("shutting down content-service gracefully")
	httpCtx, httpCancel := context.WithTimeout(context.Background(), 11*time.Second)
	defer httpCancel()
	if err := httpServer.Shutdown(httpCtx); err != nil {
		logger.Warn("HTTP shutdown timed out", "err", err)
	}

	otelCtx, otelCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer otelCancel()
	_ = shutdownOtel(otelCtx)
}
