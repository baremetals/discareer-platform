package httpadapter

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"discareer.co.uk/core-api/internal/application"
	"discareer.co.uk/core-api/internal/domain"
)

const maxJSONBodyBytes = 1 << 20 // 1 MiB

type AuthHandler struct {
	authSvc        *application.AuthService
	enableDevToken bool
}

func NewAuthHandler(authSvc *application.AuthService, enableDevToken bool) *AuthHandler {
	return &AuthHandler{
		authSvc:        authSvc,
		enableDevToken: enableDevToken,
	}
}

func (h *AuthHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/identity/auth", withRouteTimeout(crudRouteTimeout, h.registerUser))
	mux.HandleFunc("POST /api/identity/auth/verify-register-otp", withRouteTimeout(crudRouteTimeout, h.verifyRegisterOTP))
	mux.HandleFunc("POST /api/identity/auth/resend-otp-code", withRouteTimeout(crudRouteTimeout, h.resendOTP))
	mux.HandleFunc("POST /api/identity/auth/login", withRouteTimeout(crudRouteTimeout, h.login))
	mux.HandleFunc("POST /api/identity/auth/verify-login-otp", withRouteTimeout(crudRouteTimeout, h.verifyLoginOTP))
	mux.HandleFunc("POST /api/identity/auth/provider", withRouteTimeout(crudRouteTimeout, h.providerLogin))
	mux.HandleFunc("POST /api/identity/auth/request-restore", withRouteTimeout(crudRouteTimeout, h.requestRestore))
	mux.HandleFunc("POST /api/identity/auth/confirm-restore", withRouteTimeout(crudRouteTimeout, h.confirmRestore))

	if h.enableDevToken {
		mux.HandleFunc("POST /api/identity/auth/dev-token", withRouteTimeout(crudRouteTimeout, h.devToken))
	}
}

func writeCustomResponse(w http.ResponseWriter, statusCode int, message string, data any) {
	writeJSON(w, statusCode, map[string]any{
		"data":       data,
		"message":    message,
		"statusCode": statusCode,
	})
}

func (h *AuthHandler) writeAuthError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrUserAlreadyExists):
		writeJSON(w, http.StatusConflict, map[string]string{"detail": err.Error()})
	case errors.Is(err, domain.ErrUserBanned), errors.Is(err, domain.ErrProviderMismatch), errors.Is(err, domain.ErrForbidden):
		writeJSON(w, http.StatusForbidden, map[string]string{"detail": err.Error()})
	case errors.Is(err, domain.ErrResendLimitReached), errors.Is(err, domain.ErrResendCooldown):
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"detail": err.Error()})
	case errors.Is(err, domain.ErrInvalidOTP), errors.Is(err, domain.ErrAccountNotDeleted):
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": err.Error()})
	case errors.Is(err, domain.ErrUnauthorized):
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": err.Error()})
	case errors.Is(err, domain.ErrUserNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": err.Error()})
	default:
		slog.Error("identity auth internal error", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "internal server error"})
	}
}

func (h *AuthHandler) registerUser(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var body struct {
		Email         string `json:"email"`
		FirstName     string `json:"firstName"`
		LastName      string `json:"lastName"`
		AcceptedTerms bool   `json:"acceptedTerms"`
		AppType       string `json:"appType"`
		Channel       string `json:"channel"`
		Intent        string `json:"intent"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Email == "" || body.FirstName == "" || body.LastName == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "email, firstName, and lastName are required"})
		return
	}
	if !body.AcceptedTerms {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "you must accept the terms of service"})
		return
	}

	err := h.authSvc.InitiateRegistration(r.Context(), application.RegisterInput{
		Email:         body.Email,
		FirstName:     body.FirstName,
		LastName:      body.LastName,
		AcceptedTerms: body.AcceptedTerms,
		AppType:       body.AppType,
		Channel:       body.Channel,
		Intent:        body.Intent,
	})
	if err != nil {
		h.writeAuthError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *AuthHandler) verifyRegisterOTP(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var body struct {
		Email            string `json:"email"`
		VerificationCode string `json:"verificationCode"`
		SnakeCode        string `json:"verification_code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid request body"})
		return
	}
	code := body.VerificationCode
	if code == "" {
		code = body.SnakeCode
	}
	if body.Email == "" || code == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "email and verificationCode are required"})
		return
	}

	res, err := h.authSvc.VerifyRegistrationOTP(r.Context(), body.Email, code)
	if err != nil {
		h.writeAuthError(w, err)
		return
	}
	writeCustomResponse(w, http.StatusCreated, "Email verified successfully", map[string]any{
		"verified": res.Verified,
		"url":      res.URL,
		"email":    res.Email,
	})
}

func (h *AuthHandler) resendOTP(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var body struct {
		Email  string `json:"email"`
		Prefix string `json:"prefix"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Email == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "email is required"})
		return
	}

	if err := h.authSvc.ResendOTP(r.Context(), body.Email, body.Prefix); err != nil {
		h.writeAuthError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *AuthHandler) login(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var body struct {
		Email   string `json:"email"`
		AppType string `json:"appType"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Email == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "valid email is required"})
		return
	}

	if err := h.authSvc.RequestLoginOTP(r.Context(), body.Email, body.AppType); err != nil {
		h.writeAuthError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *AuthHandler) verifyLoginOTP(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var body struct {
		Email            string `json:"email"`
		VerificationCode string `json:"verificationCode"`
		SnakeCode        string `json:"verification_code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid request body"})
		return
	}
	code := body.VerificationCode
	if code == "" {
		code = body.SnakeCode
	}
	if body.Email == "" || code == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "email and verificationCode are required"})
		return
	}

	res, err := h.authSvc.VerifyLoginOTP(r.Context(), body.Email, code)
	if err != nil {
		h.writeAuthError(w, err)
		return
	}
	writeCustomResponse(w, http.StatusOK, "Login verified successfully", map[string]any{
		"verified": res.Verified,
		"url":      res.URL,
		"email":    res.Email,
	})
}

func (h *AuthHandler) providerLogin(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var body struct {
		Email         string `json:"email"`
		FirstName     string `json:"firstName"`
		LastName      string `json:"lastName"`
		AcceptedTerms bool   `json:"acceptedTerms"`
		FirebaseID    string `json:"firebaseId"`
		IDToken       string `json:"idToken"`
		Provider      string `json:"provider"`
		ProviderID    string `json:"userProviderId"`
		Channel       string `json:"channel"`
		Intent        string `json:"intent"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid request body"})
		return
	}

	rawToken := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	if rawToken == "" {
		rawToken = strings.TrimSpace(body.IDToken)
	}

	user, err := h.authSvc.ProviderLogin(r.Context(), application.ProviderLoginInput{
		Email:         body.Email,
		FirstName:     body.FirstName,
		LastName:      body.LastName,
		AcceptedTerms: body.AcceptedTerms,
		FirebaseID:    body.FirebaseID,
		Provider:      body.Provider,
		ProviderID:    body.ProviderID,
		RawIDToken:    rawToken,
		Channel:       body.Channel,
		Intent:        body.Intent,
	})
	if err != nil {
		h.writeAuthError(w, err)
		return
	}

	writeCustomResponse(w, http.StatusOK, "Authentication successful", map[string]any{
		"id":                 user.ID,
		"firebaseId":         user.FirebaseID,
		"email":              user.Email,
		"firstName":          user.FirstName,
		"lastName":           user.LastName,
		"provider":           user.Provider,
		"subscriptionStatus": user.SubscriptionStatus,
	})
}

func (h *AuthHandler) requestRestore(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var body struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Email == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "email is required"})
		return
	}

	if err := h.authSvc.RequestRestore(r.Context(), body.Email); err != nil {
		h.writeAuthError(w, err)
		return
	}
	writeCustomResponse(w, http.StatusOK, "Verification code sent.", map[string]string{"message": "Verification code sent."})
}

func (h *AuthHandler) confirmRestore(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var body struct {
		Email            string `json:"email"`
		VerificationCode string `json:"verificationCode"`
		SnakeCode        string `json:"verification_code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid request body"})
		return
	}
	code := body.VerificationCode
	if code == "" {
		code = body.SnakeCode
	}
	if body.Email == "" || code == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "email and verificationCode are required"})
		return
	}

	msg, err := h.authSvc.ConfirmRestore(r.Context(), body.Email, code)
	if err != nil {
		h.writeAuthError(w, err)
		return
	}
	writeCustomResponse(w, http.StatusOK, msg, map[string]string{"message": msg})
}

func (h *AuthHandler) devToken(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var body struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Email == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "email is required"})
		return
	}
	tokens, err := h.authSvc.IssueDevTokenForEmail(r.Context(), body.Email)
	if err != nil {
		h.writeAuthError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tokens)
}
