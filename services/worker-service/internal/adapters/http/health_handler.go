package httpadapter

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"time"
)

type HealthHandler struct {
	ping func(ctx context.Context) error
}

func NewHealthHandler(ping func(ctx context.Context) error) *HealthHandler {
	return &HealthHandler{ping: ping}
}

func (h *HealthHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /livez", h.livez)
	mux.HandleFunc("GET /readyz", h.readyz)
}

func (h *HealthHandler) livez(w http.ResponseWriter, _ *http.Request) {
	host, _ := os.Hostname()
	writeJSON(w, http.StatusOK, map[string]string{"status": "alive", "service": "worker-service", "pod": host})
}

func (h *HealthHandler) readyz(w http.ResponseWriter, r *http.Request) {
	host, _ := os.Hostname()
	if h.ping != nil {
		pingCtx, cancel := context.WithTimeout(r.Context(), 1500*time.Millisecond)
		err := h.ping(pingCtx)
		cancel()
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{
				"status": "not_ready", "service": "worker-service", "pod": host, "dependency": "event_bus",
			})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready", "service": "worker-service", "pod": host})
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(payload)
}
