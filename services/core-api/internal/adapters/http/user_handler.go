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
	mux.HandleFunc("GET /api/users/me", h.getMe)
	mux.HandleFunc("GET /api/users/{id}", h.getUserByID)
}

func (h *UserHandler) getMe(w http.ResponseWriter, r *http.Request) {
	callerUID := r.Header.Get("X-User-Firebase-UID")
	if callerUID == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}

	user, err := h.repo.GetByFirebaseID(r.Context(), callerUID)
	if errors.Is(err, domain.ErrUserNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}

	writeUserDTO(w, user)
}

func (h *UserHandler) getUserByID(w http.ResponseWriter, r *http.Request) {
	callerUID := r.Header.Get("X-User-Firebase-UID")
	if callerUID == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}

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

	// Prevent IDOR: caller may only fetch their own user record.
	if user.FirebaseID != callerUID {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
		return
	}

	writeUserDTO(w, user)
}

func writeUserDTO(w http.ResponseWriter, user *domain.User) {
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
