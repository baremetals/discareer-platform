package httpadapter

import (
	"context"
	"net/http"
	"os"
	"sync"
	"time"
)

type DependencyCheck struct {
	Name     string
	Ping     func(ctx context.Context) error
	Optional bool
}

type HealthHandler struct {
	serviceName string
	checks      []DependencyCheck
	cacheTTL    time.Duration

	mu        sync.Mutex
	checkedAt time.Time
	lastOK    bool
	lastState map[string]string
}

func NewHealthHandler(serviceName string, checks ...DependencyCheck) *HealthHandler {
	return &HealthHandler{
		serviceName: serviceName,
		checks:      checks,
		cacheTTL:    10 * time.Second,
	}
}

func (h *HealthHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /livez", h.livez)
	mux.HandleFunc("GET /readyz", h.readyz)
}

func (h *HealthHandler) livez(w http.ResponseWriter, _ *http.Request) {
	host, _ := os.Hostname()
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "alive",
		"service": h.serviceName,
		"pod":     host,
	})
}

func (h *HealthHandler) readyz(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	cached := !h.checkedAt.IsZero() && time.Since(h.checkedAt) < h.cacheTTL
	ok := h.lastOK
	deps := make(map[string]string, len(h.lastState))
	for k, v := range h.lastState {
		deps[k] = v
	}
	h.mu.Unlock()

	if !cached {
		ok = true
		deps = make(map[string]string, len(h.checks))
		for _, chk := range h.checks {
			if chk.Ping == nil {
				continue
			}
			pingCtx, cancel := context.WithTimeout(r.Context(), 1500*time.Millisecond)
			err := chk.Ping(pingCtx)
			cancel()
			if err != nil {
				if chk.Optional {
					deps[chk.Name] = "degraded"
				} else {
					deps[chk.Name] = "down"
					ok = false
				}
			} else {
				deps[chk.Name] = "ok"
			}
		}
		h.mu.Lock()
		h.checkedAt = time.Now()
		h.lastOK = ok
		h.lastState = make(map[string]string, len(deps))
		for k, v := range deps {
			h.lastState[k] = v
		}
		h.mu.Unlock()
	}

	host, _ := os.Hostname()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"status":  "not_ready",
			"service": h.serviceName,
			"pod":     host,
			"deps":    deps,
		})
		return
	}

	statusStr := "ready"
	for _, st := range deps {
		if st == "degraded" {
			statusStr = "degraded"
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  statusStr,
		"service": h.serviceName,
		"pod":     host,
		"deps":    deps,
	})
}
