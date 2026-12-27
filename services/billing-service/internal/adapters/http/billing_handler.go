package httpadapter

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"discareer.co.uk/billing-service/internal/application"
	"discareer.co.uk/billing-service/internal/domain"
)

type subscriptionStatusDTO struct {
	UserID      int64   `json:"userId"`
	Email       string  `json:"email"`
	IsPro       bool    `json:"isPro"`
	Plan        string  `json:"plan"`
	Provider    string  `json:"provider"`
	Status      string  `json:"status"`
	ExpiresAt   string  `json:"expiresAt,omitempty"`
	ServedByPod string  `json:"servedByPod"`
	LatencyMs   float64 `json:"latencyMs"`
}

type BillingHandler struct {
	svc      *application.BillingService
	dbPing   func(ctx context.Context) error
	cacheTTL time.Duration

	mu        sync.Mutex
	checkedAt time.Time
	lastOK    bool
}

func NewBillingHandler(svc *application.BillingService, dbPing func(ctx context.Context) error) *BillingHandler {
	return &BillingHandler{
		svc:      svc,
		dbPing:   dbPing,
		cacheTTL: 10 * time.Second,
	}
}

func (h *BillingHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /livez", h.livez)
	mux.HandleFunc("GET /readyz", h.readyz)
	mux.HandleFunc("GET /api/subscription/status", h.getStatus)
}

func (h *BillingHandler) livez(w http.ResponseWriter, _ *http.Request) {
	host, _ := os.Hostname()
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "alive",
		"service": "billing-service",
		"pod":     host,
	})
}

func (h *BillingHandler) readyz(w http.ResponseWriter, r *http.Request) {
	ok := true
	if h.dbPing != nil {
		h.mu.Lock()
		cached := time.Since(h.checkedAt) < h.cacheTTL
		cachedOK := h.lastOK
		h.mu.Unlock()

		if cached {
			ok = cachedOK
		} else {
			pingCtx, cancel := context.WithTimeout(r.Context(), 1500*time.Millisecond)
			err := h.dbPing(pingCtx)
			cancel()
			ok = err == nil

			h.mu.Lock()
			h.checkedAt = time.Now()
			h.lastOK = ok
			h.mu.Unlock()
		}
	}

	host, _ := os.Hostname()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"status":  "not_ready",
			"service": "billing-service",
			"pod":     host,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ready",
		"service": "billing-service",
		"pod":     host,
	})
}

func (h *BillingHandler) getStatus(w http.ResponseWriter, r *http.Request) {
	firebaseID := r.Header.Get("X-User-Firebase-UID")
	if firebaseID == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}

	start := time.Now()
	statusView, err := h.svc.GetSubscriptionStatus(r.Context(), firebaseID)
	latencyMs := float64(time.Since(start).Microseconds()) / 1000.0

	if errors.Is(err, domain.ErrUserNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
		return
	}
	if errors.Is(err, domain.ErrUpstreamUnavailable) {
		slog.Error("upstream core-api unavailable", "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "upstream user service unavailable"})
		return
	}
	if err != nil {
		slog.Error("failed to resolve subscription status", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
		return
	}

	host, _ := os.Hostname()
	writeJSON(w, http.StatusOK, subscriptionStatusDTO{
		UserID:      statusView.UserID,
		Email:       statusView.Email,
		IsPro:       statusView.IsPro,
		Plan:        statusView.Plan,
		Provider:    statusView.Provider,
		Status:      statusView.Status,
		ExpiresAt:   statusView.ExpiresAt,
		ServedByPod: host,
		LatencyMs:   latencyMs,
	})
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(payload)
}
