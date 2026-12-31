package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"discareer.co.uk/cms"
	"discareer.co.uk/observability"
	cmsadapter "discareer.co.uk/worker-service/internal/adapters/cms"
	emailadapter "discareer.co.uk/worker-service/internal/adapters/email"
	firestoreadapter "discareer.co.uk/worker-service/internal/adapters/firestore"
	httpadapter "discareer.co.uk/worker-service/internal/adapters/http"
	rabbitmqadapter "discareer.co.uk/worker-service/internal/adapters/rabbitmq"
	"discareer.co.uk/worker-service/internal/application"
	"discareer.co.uk/worker-service/internal/domain"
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

	cmsClient := cms.NewClient(cms.Config{
		ProjectID:  os.Getenv("SANITY_PROJECT_ID"),
		Dataset:    os.Getenv("SANITY_DATASET"),
		APIVersion: os.Getenv("SANITY_API_VERSION"),
		APIToken:   os.Getenv("SANITY_API_TOKEN"),
	})
	templateProvider := cmsadapter.NewSanityTemplateProvider(cmsClient)

	var notificationStore ports.InAppNotificationStore
	var firestoreRepo *firestoreadapter.NotificationRepo
	var firestorePing func(context.Context) error

	repo, fsErr := firestoreadapter.NewNotificationRepo(startupCtx, os.Getenv("FIREBASE_ADMIN_KEY_JSON"))
	if fsErr != nil {
		if errors.Is(fsErr, domain.ErrStoreNotConfigured) {
			logger.Warn("FIREBASE_ADMIN_KEY_JSON not configured; in-app notifications running in degraded mode (Brevo emails unaffected)")
		} else {
			logger.Warn("failed to initialize Firestore client; in-app notifications running in degraded mode", "err", fsErr)
		}
		initErr := fsErr
		firestorePing = func(context.Context) error { return initErr }
	} else {
		firestoreRepo = repo
		notificationStore = repo
		firestorePing = repo.Ping
	}

	inAppSvc := application.NewInAppNotificationService(notificationStore, templateProvider)
	otpHandler := application.NewOTPNotificationHandler(emailSender).WithInAppService(inAppSvc)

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
	// Both dependencies are optional on /readyz so a transient RabbitMQ blip never pulls
	// /api/notifications out of Envoy rotation and missing Firebase creds never break Brevo emails.
	httpadapter.NewHealthHandler("worker-service",
		httpadapter.DependencyCheck{Name: "event_bus", Ping: consumer.Ping, Optional: true},
		httpadapter.DependencyCheck{Name: "firestore", Ping: firestorePing, Optional: true},
	).RegisterRoutes(mux)
	httpadapter.NewNotificationHandler(inAppSvc).RegisterRoutes(mux)

	httpServer := &http.Server{
		Addr:              ":8002",
		Handler:           observability.HTTPMiddleware("worker-service", mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		logger.Info("worker-service HTTP server listening", "addr", ":8002")
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("HTTP server error", "err", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	logger.Info("shutting down worker-service gracefully")
	cancelRun()

	// Drain HTTP (11s > 10s per-route deadline) and RabbitMQ (16s > 15s per-message timeout) concurrently.
	var drainWG sync.WaitGroup
	drainWG.Add(2)

	go func() {
		defer drainWG.Done()
		httpCtx, httpCancel := context.WithTimeout(context.Background(), 11*time.Second)
		defer httpCancel()
		if err := httpServer.Shutdown(httpCtx); err != nil {
			logger.Warn("HTTP server shutdown timed out", "err", err)
		}
	}()

	go func() {
		defer drainWG.Done()
		select {
		case <-consumerDone:
		case <-time.After(16 * time.Second):
			logger.Warn("consumer drain timed out")
		}
	}()

	drainWG.Wait()

	if firestoreRepo != nil {
		if err := firestoreRepo.Close(); err != nil {
			logger.Warn("firestore close error", "err", err)
		}
	}
	if err := consumer.Close(); err != nil {
		logger.Warn("consumer close error", "err", err)
	}

	otelCtx, otelCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer otelCancel()
	_ = shutdownOtel(otelCtx)
}
