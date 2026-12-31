package httpadapter

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"discareer.co.uk/worker-service/internal/application"
	"discareer.co.uk/worker-service/internal/domain"
)

const (
	notificationRouteTimeout = 10 * time.Second
	maxMarkAllReadBodyBytes  = 16 << 10 // 16 KiB
)

func withRouteTimeout(d time.Duration, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), d)
		defer cancel()
		next(w, r.WithContext(ctx))
	}
}

type NotificationHandler struct {
	svc *application.InAppNotificationService
}

func NewNotificationHandler(svc *application.InAppNotificationService) *NotificationHandler {
	return &NotificationHandler{svc: svc}
}

func (h *NotificationHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/notifications", withRouteTimeout(notificationRouteTimeout, h.listNotifications))
	mux.HandleFunc("PATCH /api/notifications/mark-all-read", withRouteTimeout(notificationRouteTimeout, h.markAllRead))
	mux.HandleFunc("PATCH /api/notifications/{notification_id}/read", withRouteTimeout(notificationRouteTimeout, h.markRead))
	mux.HandleFunc("DELETE /api/notifications/{notification_id}", withRouteTimeout(notificationRouteTimeout, h.deleteNotification))
}

type notificationDTO struct {
	ID                  string  `json:"id"`
	Title               string  `json:"title"`
	UserID              string  `json:"userId"`
	Type                *string `json:"type"`
	Message             string  `json:"message"`
	Read                bool    `json:"read"`
	CreatedAt           *int64  `json:"createdAt"`
	ItemID              any     `json:"itemId"`
	PrimaryButtonText   *string `json:"primaryButtonText"`
	SecondaryButtonText *string `json:"secondaryButtonText"`
	LogoURL             *string `json:"logoUrl"`
	Active              *bool   `json:"active"`
}

func toNotificationDTO(n domain.InAppNotification) notificationDTO {
	return notificationDTO{
		ID:                  n.ID,
		Title:               n.Title,
		UserID:              n.UserID,
		Type:                n.Type,
		Message:             n.Message,
		Read:                n.Read,
		CreatedAt:           n.CreatedAt,
		ItemID:              n.ItemID,
		PrimaryButtonText:   n.PrimaryButtonText,
		SecondaryButtonText: n.SecondaryButtonText,
		LogoURL:             n.LogoURL,
		Active:              n.Active,
	}
}

func (h *NotificationHandler) listNotifications(w http.ResponseWriter, r *http.Request) {
	callerUID := strings.TrimSpace(r.Header.Get("X-User-Firebase-UID"))
	if callerUID == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return
	}

	rawUnread := strings.TrimSpace(r.URL.Query().Get("unread_only"))
	unreadOnly := strings.EqualFold(rawUnread, "true") || rawUnread == "1"

	limit := domain.DefaultNotificationsLimit
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid limit parameter"})
			return
		}
		limit = parsed
	}

	items, err := h.svc.ListNotifications(r.Context(), callerUID, limit, unreadOnly)
	if err != nil {
		h.writeNotificationError(w, err, "Not authorized to view notifications")
		return
	}

	dtos := make([]notificationDTO, 0, len(items))
	for _, item := range items {
		dtos = append(dtos, toNotificationDTO(item))
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"statusCode": http.StatusOK,
		"message":    "Success",
		"data":       dtos,
	})
}

func (h *NotificationHandler) markRead(w http.ResponseWriter, r *http.Request) {
	callerUID := strings.TrimSpace(r.Header.Get("X-User-Firebase-UID"))
	if callerUID == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return
	}

	notificationID := r.PathValue("notification_id")
	if err := h.svc.MarkRead(r.Context(), notificationID, callerUID); err != nil {
		h.writeNotificationError(w, err, "Not authorized to update this notification")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *NotificationHandler) markAllRead(w http.ResponseWriter, r *http.Request) {
	callerUID := strings.TrimSpace(r.Header.Get("X-User-Firebase-UID"))
	if callerUID == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxMarkAllReadBodyBytes)
	rawBody, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"detail": "request body too large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid request body"})
		return
	}
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := json.Unmarshal(rawBody, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid request body"})
		return
	}
	if body.IDs == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "ids array is required"})
		return
	}

	if err := h.svc.MarkManyRead(r.Context(), callerUID, body.IDs); err != nil {
		h.writeNotificationError(w, err, "Not authorized to update notifications")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *NotificationHandler) deleteNotification(w http.ResponseWriter, r *http.Request) {
	callerUID := strings.TrimSpace(r.Header.Get("X-User-Firebase-UID"))
	if callerUID == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return
	}

	notificationID := r.PathValue("notification_id")
	if err := h.svc.DeleteNotification(r.Context(), notificationID, callerUID); err != nil {
		h.writeNotificationError(w, err, "Not authorized to delete this notification")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *NotificationHandler) writeNotificationError(w http.ResponseWriter, err error, forbiddenMsg string) {
	switch {
	case errors.Is(err, domain.ErrInvalidInput):
		var verr *domain.ValidationError
		msg := "invalid request"
		if errors.As(err, &verr) {
			msg = verr.Error()
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": msg})
	case errors.Is(err, domain.ErrForbidden):
		writeJSON(w, http.StatusForbidden, map[string]string{"detail": forbiddenMsg})
	case errors.Is(err, domain.ErrNotificationNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": "Notification not found"})
	case errors.Is(err, domain.ErrStoreNotConfigured):
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"detail": "notification service unavailable"})
	case errors.Is(err, domain.ErrStoreUnavailable):
		slog.Error("firestore notification store error", "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"detail": "notification store unavailable"})
	default:
		slog.Error("notification handler internal error", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "internal server error"})
	}
}
