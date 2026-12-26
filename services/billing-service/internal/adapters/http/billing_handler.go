package httpadapter

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"

	"discareer.co.uk/billing-service/internal/application"
	"discareer.co.uk/billing-service/internal/domain"
)

type BillingHandler struct {
	svc *application.BillingService
}

func NewBillingHandler(svc *application.BillingService) *BillingHandler {
	return &BillingHandler{svc: svc}
}

func (h *BillingHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", h.healthz)
	mux.HandleFunc("GET /api/subscription/status", h.getStatus)
}

func (h *BillingHandler) healthz(w http.ResponseWriter, _ *http.Request) {
	host, _ := os.Hostname()
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"service": "billing-service",
		"pod":     host,
	})
}

func (h *BillingHandler) getStatus(w http.ResponseWriter, r *http.Request) {
	// Only trust the verified header injected by Envoy Gateway
	firebaseID := r.Header.Get("X-User-Firebase-UID")
	if firebaseID == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}

	view, err := h.svc.GetSubscriptionStatus(r.Context(), firebaseID)
	if errors.Is(err, domain.ErrUserNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
		return
	}
	if err != nil {
		slog.Error("failed to resolve subscription status", "firebase_id", firebaseID, "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "upstream user service unavailable"})
		return
	}

	writeJSON(w, http.StatusOK, view)
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(payload)
}