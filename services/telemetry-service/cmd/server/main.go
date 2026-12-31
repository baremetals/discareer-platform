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

	"discareer.co.uk/observability"
	httpadapter "discareer.co.uk/telemetry-service/internal/adapters/http"
	oteladapter "discareer.co.uk/telemetry-service/internal/adapters/otel"
	slogadapter "discareer.co.uk/telemetry-service/internal/adapters/slog"
	"discareer.co.uk/telemetry-service/internal/application"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	startupCtx, cancelStartup := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelStartup()

	shutdownOtel, err := observability.Init(startupCtx, "telemetry-service")
	if err != nil {
		logger.Error("failed to init observability", "err", err)
		os.Exit(1)
	}

	env := strings.TrimSpace(os.Getenv("ENVIRONMENT"))
	if env == "" {
		env = "development"
	}

	svc := application.NewTelemetryService(
		slogadapter.NewSink(logger),
		oteladapter.NewMetrics(),
		env,
	)

	mux := http.NewServeMux()
	httpadapter.NewHealthHandler("telemetry-service").RegisterRoutes(mux)
	httpadapter.NewTelemetryHandler(svc).RegisterRoutes(mux)

	httpServer := &http.Server{
		Addr:              ":8004",
		Handler:           observability.HTTPMiddleware("telemetry-service", mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		logger.Info("telemetry-service HTTP listening", "addr", ":8004", "environment", env)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("HTTP server error", "err", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	logger.Info("shutting down telemetry-service gracefully")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(ctx)

	otelCtx, otelCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer otelCancel()
	_ = shutdownOtel(otelCtx)
}
