package httpadapter

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"discareer.co.uk/core-api/internal/application"
	"discareer.co.uk/core-api/internal/domain"
)

const maxJSONBodyBytes = 1 << 20 // 1 MiB

type AuthHandler struct {
	authSvc *application.AuthService
}

func NewAuthHandler(authSvc *application.AuthService) *AuthHandler {
	return &AuthHandler{authSvc: authSvc}
}

func (h *AuthHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/identity/auth/login", h.login)
	mux.HandleFunc("POST /api/identity/auth/verify-login-otp", h.verifyLoginOTP)
}

func (h *AuthHandler) login(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)

	var body struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Email == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid email is required"})
		return
	}

	if err := h.authSvc.RequestLoginOTP(r.Context(), body.Email); err != nil {
		slog.Error("login otp failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to issue otp"})
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *AuthHandler) verifyLoginOTP(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)

	var body struct {
		Email            string `json:"email"`
		VerificationCode string `json:"verification_code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Email == "" || body.VerificationCode == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "email and verification_code are required"})
		return
	}

	tokens, err := h.authSvc.VerifyLoginOTP(r.Context(), body.Email, body.VerificationCode)
	if errors.Is(err, application.ErrInvalidOTP) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid or expired otp"})
		return
	}
	if errors.Is(err, domain.ErrUserNotFound) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid or expired otp"})
		return
	}
	if err != nil {
		slog.Error("verify login otp failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to verify otp"})
		return
	}

	writeJSON(w, http.StatusOK, tokens)
}