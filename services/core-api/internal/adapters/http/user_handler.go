package httpadapter

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"

	"discareer.co.uk/core-api/internal/domain"
	"discareer.co.uk/core-api/internal/ports"
)

type UserHandler struct {
	repo ports.UserRepository
}

func NewUserHandler(repo ports.UserRepository) *UserHandler {
	return &UserHandler{repo: repo}
}

func (h *UserHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", h.healthz)
	mux.HandleFunc("GET /api/users/{id}", h.getUserByID)
}

func (h *UserHandler) healthz(w http.ResponseWriter, _ *http.Request) {
	host, _ := os.Hostname()
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"service": "core-api",
		"pod":     host,
	})
}

func (h *UserHandler) getUserByID(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid user id"})
		return
	}

	user, err := h.repo.GetByID(r.Context(), id)
	if errors.Is(err, domain.ErrUserNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}

	host, _ := os.Hostname()
	writeJSON(w, http.StatusOK, map[string]any{
		"id":                 user.ID,
		"firebaseId":         user.FirebaseID,
		"email":              user.Email,
		"firstName":          user.FirstName,
		"lastName":           user.LastName,
		"subscriptionStatus": user.SubscriptionStatus,
		"servedByPod":        host,
	})
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(payload)
}