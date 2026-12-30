package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"

	geminiadapter "discareer.co.uk/ai-gateway/internal/adapters/gemini"
	grpcadapter "discareer.co.uk/ai-gateway/internal/adapters/grpc"
	httpadapter "discareer.co.uk/ai-gateway/internal/adapters/http"
	obsadapter "discareer.co.uk/ai-gateway/internal/adapters/observability"
	rabbitmqadapter "discareer.co.uk/ai-gateway/internal/adapters/rabbitmq"
	"discareer.co.uk/ai-gateway/internal/adapters/resilience"
	schemaadapter "discareer.co.uk/ai-gateway/internal/adapters/schema"
	"discareer.co.uk/ai-gateway/internal/application"
	"discareer.co.uk/ai-gateway/internal/domain"
	"discareer.co.uk/observability"
	aiv1 "discareer.co.uk/proto/discareer/ai/v1"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	startupCtx, startupCancel := context.WithTimeout(ctx, 10*time.Second)
	shutdownOtel, err := observability.Init(startupCtx, "ai-gateway")
	if err != nil {
		startupCancel()
		slog.Error("failed to initialize OpenTelemetry", "err", err)
		os.Exit(1)
	}
	defer func() {
		flushCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := shutdownOtel(flushCtx); err != nil {
			slog.Warn("otel shutdown error", "err", err)
		}
	}()

	apiKey := strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
	geminiClient, err := geminiadapter.NewClient(startupCtx, apiKey)
	startupCancel()
	if err != nil {
		slog.Error("failed to initialize Gemini client", "err", err)
		os.Exit(1)
	}

	var redisClient *redis.Client
	var redisPing func(context.Context) error
	if redisURL := strings.TrimSpace(os.Getenv("REDIS_URL")); redisURL != "" {
		opt, parseErr := redis.ParseURL(redisURL)
		if parseErr != nil {
			slog.Error("invalid REDIS_URL", "err", parseErr)
			os.Exit(1)
		}
		redisClient = redis.NewClient(opt)
		defer func() { _ = redisClient.Close() }()
		redisPing = func(pingCtx context.Context) error {
			return redisClient.Ping(pingCtx).Err()
		}
	}

	var scripter redis.Scripter
	if redisClient != nil {
		scripter = redisClient
	}

	globalRPM := envInt("AI_RPM_LIMIT_GLOBAL", 60)
	reservePct := envInt("AI_RPM_INTERACTIVE_RESERVE_PCT", 80)
	cbThreshold := envInt("AI_CB_FAILURE_THRESHOLD", 5)
	cbResetSec := envInt("AI_CB_RESET_TIMEOUT_SECONDS", 30)

	limiter := resilience.NewPriorityRateLimiter(scripter, globalRPM, reservePct)
	breaker := resilience.NewCircuitBreaker(cbThreshold, time.Duration(cbResetSec)*time.Second)
	validator := schemaadapter.NewValidator(128)
	metrics := obsadapter.NewMetrics()

	routerCfg := domain.ModelRouterConfig{
		domain.ModelTierFast: {
			PrimaryModel:  envString("AI_MODEL_FAST", "gemini-3.5-flash-lite"),
			FallbackModel: envString("AI_MODEL_FAST_FALLBACK", "gemini-3.5-flash"),
		},
		domain.ModelTierBalanced: {
			PrimaryModel:  envString("AI_MODEL_BALANCED", "gemini-3.5-flash"),
			FallbackModel: envString("AI_MODEL_BALANCED_FALLBACK", "gemini-3.5-flash-lite"),
		},
		domain.ModelTierReasoning: {
			PrimaryModel:  envString("AI_MODEL_REASONING", "gemini-3.5-flash"),
			FallbackModel: envString("AI_MODEL_REASONING_FALLBACK", "gemini-3.5-flash-lite"),
		},
	}

	inferenceSvc := application.NewInferenceService(geminiClient, validator, limiter, breaker, metrics, application.InferenceConfig{
		Models: routerCfg,
	})
	streamSvc := application.NewStreamService(geminiClient, validator, limiter, breaker, metrics, application.StreamConfig{
		Models: routerCfg,
	})

	// Optional RabbitMQ async job worker (enabled when RABBITMQ_URL is set via overlay env).
	var (
		amqpConsumer     *rabbitmqadapter.Consumer
		amqpPublisher    *rabbitmqadapter.Publisher
		amqpReady        func() bool
		workerDone       chan struct{}
		workerCancelFunc context.CancelFunc
	)
	if amqpURL := strings.TrimSpace(os.Getenv("RABBITMQ_URL")); amqpURL != "" {
		amqpPublisher = rabbitmqadapter.NewPublisher(amqpURL)
		defer func() { _ = amqpPublisher.Close() }()

		jobStateStore := resilience.NewRedisJobStateStore(redisClient)
		processor := application.NewAsyncJobProcessor(inferenceSvc, jobStateStore, amqpPublisher)

		prefetch := envInt("AI_WORKER_PREFETCH", 2)
		amqpConsumer = rabbitmqadapter.NewConsumer(amqpURL, prefetch)
		amqpReady = amqpConsumer.Ready

		workerCtx, cancelWorker := context.WithCancel(ctx)
		workerCancelFunc = cancelWorker
		workerDone = make(chan struct{})
		go func() {
			defer close(workerDone)
			_ = amqpConsumer.Start(workerCtx, processor)
		}()
	}

	grpcPort := envString("GRPC_PORT", "50052")
	grpcLis, err := net.Listen("tcp", ":"+grpcPort)
	if err != nil {
		slog.Error("failed to listen gRPC port", "port", grpcPort, "err", err)
		os.Exit(1)
	}

	grpcOpts := append(
		[]grpc.ServerOption{grpc.MaxRecvMsgSize(grpcadapter.MaxRecvMsgSizeBytes)},
		observability.GRPCServerOptions("ai-gateway")...,
	)
	grpcServer := grpc.NewServer(grpcOpts...)
	aiv1.RegisterAIGatewayServiceServer(grpcServer, grpcadapter.NewServer(inferenceSvc, streamSvc))

	httpPort := envString("HTTP_PORT", "8003")
	mux := http.NewServeMux()
	healthHandler := httpadapter.NewHealthHandler(geminiClient.Ready, redisPing, 20*time.Second, amqpReady)
	healthHandler.Register(mux)
	httpServer := &http.Server{
		Addr:              ":" + httpPort,
		Handler:           observability.HTTPMiddleware("ai-gateway", mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 2)
	go func() {
		slog.Info("ai-gateway gRPC listening", "port", grpcPort)
		if serveErr := grpcServer.Serve(grpcLis); serveErr != nil {
			errCh <- serveErr
		}
	}()
	go func() {
		slog.Info("ai-gateway health HTTP listening", "port", httpPort)
		if serveErr := httpServer.ListenAndServe(); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
	}()

	select {
	case <-ctx.Done():
		slog.Info("ai-gateway shutting down")
	case serveErr := <-errCh:
		slog.Error("server exited unexpectedly", "err", serveErr)
	}

	if workerCancelFunc != nil {
		workerCancelFunc()
		select {
		case <-workerDone:
		case <-time.After(16 * time.Second):
			slog.Warn("timed out waiting for ai.jobs worker drain")
		}
		_ = amqpConsumer.Close()
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	grpcDone := make(chan struct{})
	go func() {
		grpcServer.GracefulStop()
		close(grpcDone)
	}()
	select {
	case <-grpcDone:
	case <-shutdownCtx.Done():
		grpcServer.Stop()
	}

	httpShutdownCtx, httpCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer httpCancel()
	if err := httpServer.Shutdown(httpShutdownCtx); err != nil {
		slog.Warn("health server shutdown error", "err", err)
	}
}

func envString(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}
