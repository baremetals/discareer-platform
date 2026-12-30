package httpadapter

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"
)

type HealthHandler struct {
	geminiReady func() bool
	redisPing   func(ctx context.Context) error
	cacheTTL    time.Duration

	mu          sync.Mutex
	cachedAt    time.Time
	cachedRedis string
}

func NewHealthHandler(geminiReady func() bool, redisPing func(ctx context.Context) error, cacheTTL time.Duration) *HealthHandler {
	if cacheTTL <= 0 {
		cacheTTL = 20 * time.Second
	}
	return &HealthHandler{
		geminiReady: geminiReady,
		redisPing:   redisPing,
		cacheTTL:    cacheTTL,
	}
}

func (h *HealthHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /livez", h.Livez)
	mux.HandleFunc("GET /readyz", h.Readyz)
}

func (h *HealthHandler) Livez(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "alive"})
}

func (h *HealthHandler) Readyz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if h.geminiReady == nil || !h.geminiReady() {
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "not_ready", "gemini": "uninitialized"})
		return
	}

	redisStatus := h.checkRedisCached(r.Context())
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status": "ready",
		"gemini": "ok",
		"redis":  redisStatus,
	})
}

func (h *HealthHandler) checkRedisCached(ctx context.Context) string {
	if h.redisPing == nil {
		return "disabled"
	}

	h.mu.Lock()
	if !h.cachedAt.IsZero() && time.Since(h.cachedAt) < h.cacheTTL {
		status := h.cachedRedis
		h.mu.Unlock()
		return status
	}
	h.mu.Unlock()

	pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	status := "ok"
	if err := h.redisPing(pingCtx); err != nil {
		// Rate limiter fails open to local limiter so pods stay ready during Upstash blips.
		status = "degraded"
	}

	h.mu.Lock()
	h.cachedAt = time.Now()
	h.cachedRedis = status
	h.mu.Unlock()
	return status
}
