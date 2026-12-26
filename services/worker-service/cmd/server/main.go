package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"discareer.co.uk/observability"
	emailadapter "discareer.co.uk/worker-service/internal/adapters/email"
	httpadapter "discareer.co.uk/worker-service/internal/adapters/http"
	rabbitmqadapter "discareer.co.uk/worker-service/internal/adapters/rabbitmq"
	"discareer.co.uk/worker-service/internal/application"
	"discareer.co.uk/worker-service/internal/ports"
)

func initEmailSender() (ports.EmailSender, error) {
	provider := strings.ToLower(strings.TrimSpace(os.Getenv("EMAIL_PROVIDER")))
	if provider == "" {
		provider = "console"
	}
	switch provider {
	case "console":
		return emailadapter.NewConsoleSender(os.Getenv("LOG_DEV_OTP") == "true"), nil
	case "brevo":
		return emailadapter.NewBrevoSender(emailadapter.BrevoConfig{
			APIKey:    os.Getenv("BREVO_API_KEY"),
			FromEmail: os.Getenv("EMAIL_FROM_EMAIL"),
			FromName:  os.Getenv("EMAIL_FROM_NAME"),
		})
	default:
		return nil, fmt.Errorf("unsupported EMAIL_PROVIDER %q (supported: console, brevo)", provider)
	}
}

func initConsumer() (ports.EventConsumer, error) {
	provider := strings.ToLower(strings.TrimSpace(os.Getenv("EVENT_BUS_PROVIDER")))
	if provider == "" {
		provider = "rabbitmq"
	}
	switch provider {
	case "rabbitmq":
		return rabbitmqadapter.NewConsumer(os.Getenv("RABBITMQ_URL")), nil
	default:
		return nil, fmt.Errorf("unsupported EVENT_BUS_PROVIDER %q (supported: rabbitmq)", provider)
	}
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	startupCtx, cancelStartup := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelStartup()

	shutdownOtel, err := observability.Init(startupCtx, "worker-service")
	if err != nil {
		logger.Error("failed to init observability", "err", err)
		os.Exit(1)
	}

	emailSender, err := initEmailSender()
	if err != nil {
		logger.Error("failed to init email sender", "err", err)
		os.Exit(1)
	}

	consumer, err := initConsumer()
	if err != nil {
		logger.Error("failed to init event consumer", "err", err)
		os.Exit(1)
	}
	defer consumer.Close()

	otpHandler := application.NewOTPNotificationHandler(emailSender)

	runCtx, cancelRun := context.WithCancel(context.Background())
	defer cancelRun()

	consumerDone := make(chan struct{})
	go func() {
		defer close(consumerDone)
		if err := consumer.Start(runCtx, otpHandler.Handle); err != nil {
			logger.Error("consumer stopped with error", "err", err)
		}
	}()

	mux := http.NewServeMux()
	httpadapter.NewHealthHandler(consumer.Ping).RegisterRoutes(mux)
	httpServer := &http.Server{
		Addr:              ":8002",
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		logger.Info("worker-service health endpoint listening", "addr", ":8002")
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("HTTP health server error", "err", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	logger.Info("shutting down worker-service gracefully")
	cancelRun()

	select {
	case <-consumerDone:
	case <-time.After(16 * time.Second):
		logger.Warn("consumer drain timed out")
	}

	httpCtx, httpCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer httpCancel()
	_ = httpServer.Shutdown(httpCtx)

	otelCtx, otelCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer otelCancel()
	_ = shutdownOtel(otelCtx)
}
