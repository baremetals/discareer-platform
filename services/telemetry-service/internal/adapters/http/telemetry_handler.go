package httpadapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"discareer.co.uk/telemetry-service/internal/application"
	"discareer.co.uk/telemetry-service/internal/domain"
)

const (
	routeTimeout      = 10 * time.Second
	maxClientLogBytes = 16 << 10 // 16 KiB body cap
)

type TelemetryHandler struct {
	svc *application.TelemetryService
}

func NewTelemetryHandler(svc *application.TelemetryService) *TelemetryHandler {
	return &TelemetryHandler{svc: svc}
}

func (h *TelemetryHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/client-logs", withRouteTimeout(routeTimeout, h.ingestClientLog))
}

func withRouteTimeout(d time.Duration, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), d)
		defer cancel()
		next(w, r.WithContext(ctx))
	}
}

type rawClientLogPayload struct {
	Level            *string         `json:"level"`
	Platform         *string         `json:"platform"`
	Environment      *string         `json:"environment"`
	AppVersion       *string         `json:"appVersion"`
	AppVersionSnake  *string         `json:"app_version"`
	BuildNumber      *string         `json:"buildNumber"`
	BuildNumberSnake *string         `json:"build_number"`
	OSVersion        *string         `json:"osVersion"`
	OSVersionSnake   *string         `json:"os_version"`
	ErrorType        *string         `json:"errorType"`
	ErrorTypeSnake   *string         `json:"error_type"`
	Message          *string         `json:"message"`
	Stack            *string         `json:"stack"`
	Endpoint         *string         `json:"endpoint"`
	Screen           *string         `json:"screen"`
	StatusCode       json.RawMessage `json:"statusCode"`
	StatusCodeSnake  json.RawMessage `json:"status_code"`
	UserID           json.RawMessage `json:"userId"`
	UserIDSnake      json.RawMessage `json:"user_id"`
	Context          json.RawMessage `json:"context"`
}

func firstNonNilString(primary, fallback *string) string {
	if primary != nil {
		return *primary
	}
	if fallback != nil {
		return *fallback
	}
	return ""
}

func parseStrictOptionalInt(primary, fallback json.RawMessage) (*int, error) {
	raw := primary
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = fallback
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	// Reject strings, booleans, floats, objects, arrays
	if trimmed[0] == '"' || trimmed[0] == '{' || trimmed[0] == '[' || bytes.ContainsAny(trimmed, ".eE") {
		return nil, &domain.ValidationError{Detail: "statusCode must be an integer"}
	}
	val, err := strconv.Atoi(string(trimmed))
	if err != nil {
		return nil, &domain.ValidationError{Detail: "statusCode must be an integer"}
	}
	return &val, nil
}

func parsePolymorphicUserID(primary, fallback json.RawMessage) (strVal string, intVal *int64, hasVal bool, err error) {
	raw := primary
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = fallback
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", nil, false, nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return "", nil, false, &domain.ValidationError{Detail: "userId must be a string or integer"}
		}
		return s, nil, true, nil
	}
	if trimmed[0] == '{' || trimmed[0] == '[' || bytes.ContainsAny(trimmed, ".eE") {
		return "", nil, false, &domain.ValidationError{Detail: "userId must be a string or integer"}
	}
	n, err := strconv.ParseInt(string(trimmed), 10, 64)
	if err != nil {
		return "", nil, false, &domain.ValidationError{Detail: "userId must be a string or integer"}
	}
	return "", &n, true, nil
}

func parseOptionalContext(raw json.RawMessage) (map[string]any, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	if trimmed[0] != '{' {
		return nil, &domain.ValidationError{Detail: "context must be a JSON object"}
	}
	var m map[string]any
	if err := json.Unmarshal(trimmed, &m); err != nil {
		return nil, &domain.ValidationError{Detail: "context must be a valid JSON object"}
	}
	return m, nil
}

func (h *TelemetryHandler) ingestClientLog(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxClientLogBytes)
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"detail": "request body exceeds 16 KiB limit"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid request body"})
		return
	}
	if len(bytes.TrimSpace(bodyBytes)) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid request body"})
		return
	}

	var raw rawClientLogPayload
	if err := json.Unmarshal(bodyBytes, &raw); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid JSON payload"})
		return
	}

	statusCode, err := parseStrictOptionalInt(raw.StatusCode, raw.StatusCodeSnake)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"detail": err.Error()})
		return
	}
	userIDStr, userIDInt, hasUserID, err := parsePolymorphicUserID(raw.UserID, raw.UserIDSnake)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"detail": err.Error()})
		return
	}
	ctxMap, err := parseOptionalContext(raw.Context)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"detail": err.Error()})
		return
	}

	input := domain.ClientLogInput{
		Level:        firstNonNilString(raw.Level, nil),
		Platform:     firstNonNilString(raw.Platform, nil),
		Environment:  firstNonNilString(raw.Environment, nil),
		AppVersion:   firstNonNilString(raw.AppVersion, raw.AppVersionSnake),
		BuildNumber:  firstNonNilString(raw.BuildNumber, raw.BuildNumberSnake),
		OSVersion:    firstNonNilString(raw.OSVersion, raw.OSVersionSnake),
		ErrorType:    firstNonNilString(raw.ErrorType, raw.ErrorTypeSnake),
		Message:      firstNonNilString(raw.Message, nil),
		Stack:        firstNonNilString(raw.Stack, nil),
		Endpoint:     firstNonNilString(raw.Endpoint, nil),
		Screen:       firstNonNilString(raw.Screen, nil),
		StatusCode:   statusCode,
		UserID:       userIDStr,
		HasUserID:    hasUserID,
		UserIDInt:    userIDInt,
		Context:      ctxMap,
		ClientSource: clampRunes(strings.TrimSpace(r.Header.Get("X-Client-Source")), 64),
	}

	if err := h.svc.IngestClientLog(r.Context(), input); err != nil {
		var valErr *domain.ValidationError
		if errors.As(err, &valErr) || errors.Is(err, domain.ErrValidation) {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"detail": err.Error()})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "internal server error"})
		return
	}

	writeJSON(w, http.StatusAccepted, map[string]string{"status": "accepted"})
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(payload)
}

func clampRunes(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	return string([]rune(s)[:maxRunes])
}
