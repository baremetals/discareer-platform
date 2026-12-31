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

type UserHandler struct {
	svc *application.UserService
}

func NewUserHandler(svc *application.UserService) *UserHandler {
	return &UserHandler{svc: svc}
}

func (h *UserHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/users/me", withRouteTimeout(crudRouteTimeout, h.getMe))
	mux.HandleFunc("PATCH /api/users/me", withRouteTimeout(crudRouteTimeout, h.updateMe))
	mux.HandleFunc("DELETE /api/users/me", withRouteTimeout(crudRouteTimeout, h.deleteMe))
	mux.HandleFunc("PATCH /api/users/me/device-settings", withRouteTimeout(crudRouteTimeout, h.updateDeviceSettings))
	mux.HandleFunc("GET /api/users/me/details/completion-status", withRouteTimeout(crudRouteTimeout, h.getCompletionStatus))
}

type userDeviceDTO struct {
	DeviceID                string         `json:"deviceId"`
	DeviceName              *string        `json:"deviceName"`
	DeviceType              *string        `json:"deviceType"`
	DeviceModel             *string        `json:"deviceModel"`
	DeviceOSVersion         *string        `json:"deviceOSVersion"`
	AppVersion              *string        `json:"appVersion"`
	FCMToken                *string        `json:"fcmToken"`
	IsActive                bool           `json:"isActive"`
	LastActiveAt            int64          `json:"lastActiveAt"`
	Settings                map[string]any `json:"settings"`
	NotificationPreferences map[string]any `json:"notificationPreferences"`
}

type userDTO struct {
	ID                    int64          `json:"id"`
	FirebaseID            string         `json:"firebaseId"`
	FirstName             string         `json:"firstName"`
	LastName              string         `json:"lastName"`
	FullName              string         `json:"fullName"`
	UserAIName            *string        `json:"userAiName"`
	Email                 string         `json:"email"`
	Avatar                *string        `json:"avatar"`
	Bio                   *string        `json:"bio"`
	Status                string         `json:"status"`
	Role                  string         `json:"role"`
	CreatedAt             int64          `json:"createdAt"`
	UpdatedAt             int64          `json:"updatedAt"`
	HasTakenQuestionnaire bool           `json:"hasTakenQuestionnaire"`
	HasUserOnboarded      bool           `json:"hasUserOnboarded"`
	SelectedInterests     []string       `json:"selectedInterests"`
	SelectedCareerPaths   []string       `json:"selectedCareerPaths"`
	QuestionnaireMetaData any            `json:"questionnaireMetaData"`
	Provider              string         `json:"provider"`
	StripeCustomerID      *string        `json:"stripeCustomerId"`
	Device                *userDeviceDTO `json:"device"`
	SubscriptionStatus    string         `json:"subscriptionStatus"`
	ProfileID             *int64         `json:"profileId"`
	UserMetadata          map[string]any `json:"userMetadata"`
}

type completionTaskDTO struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	IsCompleted bool   `json:"isCompleted"`
	ActionURL   string `json:"actionUrl"`
}

type completionStatusDTO struct {
	Tasks    []completionTaskDTO `json:"tasks"`
	Progress int                 `json:"progress"`
}

func toUserDTO(u *domain.User) userDTO {
	interests := u.SelectedInterests
	if interests == nil {
		interests = []string{}
	}
	careerPaths := u.SelectedCareerPaths
	if careerPaths == nil {
		careerPaths = []string{}
	}
	meta := u.UserMetadata
	if meta == nil {
		meta = map[string]any{}
	}
	var stripeID *string
	if strings.TrimSpace(u.StripeCustomerID) != "" {
		s := u.StripeCustomerID
		stripeID = &s
	}
	var devDTO *userDeviceDTO
	if u.Device != nil {
		devDTO = &userDeviceDTO{
			DeviceID:                u.Device.DeviceID,
			DeviceName:              u.Device.DeviceName,
			DeviceType:              u.Device.DeviceType,
			DeviceModel:             u.Device.DeviceModel,
			DeviceOSVersion:         u.Device.DeviceOSVersion,
			AppVersion:              u.Device.AppVersion,
			FCMToken:                u.Device.FCMToken,
			IsActive:                u.Device.IsActive,
			LastActiveAt:            u.Device.LastActiveAt,
			Settings:                u.Device.Settings,
			NotificationPreferences: u.Device.NotificationPreferences,
		}
	}
	subStatus := strings.ToLower(strings.TrimSpace(u.SubscriptionStatus))
	if subStatus == "" {
		subStatus = "free"
	}

	return userDTO{
		ID:                    u.ID,
		FirebaseID:            u.FirebaseID,
		FirstName:             u.FirstName,
		LastName:              u.LastName,
		FullName:              u.FullName(),
		UserAIName:            u.UserAIName,
		Email:                 u.Email,
		Avatar:                u.Avatar,
		Bio:                   u.Bio,
		Status:                u.Status,
		Role:                  u.Role,
		CreatedAt:             u.CreatedAt,
		UpdatedAt:             u.UpdatedAt,
		HasTakenQuestionnaire: u.HasTakenQuestionnaire,
		HasUserOnboarded:      u.HasUserOnboarded,
		SelectedInterests:     interests,
		SelectedCareerPaths:   careerPaths,
		QuestionnaireMetaData: nil,
		Provider:              u.Provider,
		StripeCustomerID:      stripeID,
		Device:                devDTO,
		SubscriptionStatus:    subStatus,
		ProfileID:             u.ProfileID,
		UserMetadata:          meta,
	}
}

func toCompletionDTO(st *domain.CompletionStatus) completionStatusDTO {
	tasks := make([]completionTaskDTO, 0, len(st.Tasks))
	for _, t := range st.Tasks {
		tasks = append(tasks, completionTaskDTO{
			ID:          t.ID,
			Label:       t.Label,
			IsCompleted: t.IsCompleted,
			ActionURL:   t.ActionURL,
		})
	}
	return completionStatusDTO{
		Tasks:    tasks,
		Progress: st.Progress,
	}
}

func (h *UserHandler) getMe(w http.ResponseWriter, r *http.Request) {
	callerUID := r.Header.Get("X-User-Firebase-UID")
	if callerUID == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return
	}

	deviceID := r.Header.Get("x-device-id")
	user, err := h.svc.GetMe(r.Context(), callerUID, deviceID)
	if err != nil {
		h.writeUserError(w, err, http.StatusBadGateway)
		return
	}

	writeCustomResponse(w, http.StatusOK, "Request was successful.", toUserDTO(user))
}

func (h *UserHandler) updateMe(w http.ResponseWriter, r *http.Request) {
	callerUID := r.Header.Get("X-User-Firebase-UID")
	if callerUID == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var body struct {
		Email                 *string   `json:"email"`
		FirstName             *string   `json:"firstName"`
		LastName              *string   `json:"lastName"`
		Avatar                *string   `json:"avatar"`
		Bio                   *string   `json:"bio"`
		HasTakenQuestionnaire *bool     `json:"hasTakenQuestionnaire"`
		HasUserOnboarded      *bool     `json:"hasUserOnboarded"`
		SelectedInterests     *[]string `json:"selectedInterests"`
		SelectedCareerPaths   *[]string `json:"selectedCareerPaths"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid request body"})
		return
	}

	updated, err := h.svc.UpdateMe(r.Context(), callerUID, domain.UserPatch{
		Email:                 body.Email,
		FirstName:             body.FirstName,
		LastName:              body.LastName,
		Avatar:                body.Avatar,
		Bio:                   body.Bio,
		HasTakenQuestionnaire: body.HasTakenQuestionnaire,
		HasUserOnboarded:      body.HasUserOnboarded,
		SelectedInterests:     body.SelectedInterests,
		SelectedCareerPaths:   body.SelectedCareerPaths,
	})
	if err != nil {
		// Legacy UpdateUserProfileUseCase returns 400 when Firebase rejects email update.
		h.writeUserError(w, err, http.StatusBadRequest)
		return
	}

	writeCustomResponse(w, http.StatusAccepted, "User profile updated successfully.", toUserDTO(updated))
}

func (h *UserHandler) deleteMe(w http.ResponseWriter, r *http.Request) {
	callerUID := r.Header.Get("X-User-Firebase-UID")
	if callerUID == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return
	}

	if err := h.svc.DeleteMe(r.Context(), callerUID); err != nil {
		h.writeUserError(w, err, http.StatusBadGateway)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *UserHandler) updateDeviceSettings(w http.ResponseWriter, r *http.Request) {
	callerUID := r.Header.Get("X-User-Firebase-UID")
	if callerUID == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var body struct {
		DeviceID                string         `json:"deviceId"`
		FCMToken                *string        `json:"fcmToken"`
		DeviceName              *string        `json:"deviceName"`
		DeviceType              *string        `json:"deviceType"`
		DeviceOSVersion         *string        `json:"deviceOSVersion"`
		DeviceModel             *string        `json:"deviceModel"`
		AppVersion              *string        `json:"appVersion"`
		Settings                map[string]any `json:"settings"`
		NotificationPreferences map[string]any `json:"notificationPreferences"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid request body"})
		return
	}

	if err := h.svc.UpdateDeviceSettings(r.Context(), callerUID, domain.DeviceSettingsPatch{
		DeviceID:                body.DeviceID,
		FCMToken:                body.FCMToken,
		DeviceName:              body.DeviceName,
		DeviceType:              body.DeviceType,
		DeviceOSVersion:         body.DeviceOSVersion,
		DeviceModel:             body.DeviceModel,
		AppVersion:              body.AppVersion,
		Settings:                body.Settings,
		NotificationPreferences: body.NotificationPreferences,
	}); err != nil {
		h.writeUserError(w, err, http.StatusBadGateway)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *UserHandler) getCompletionStatus(w http.ResponseWriter, r *http.Request) {
	callerUID := r.Header.Get("X-User-Firebase-UID")
	if callerUID == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return
	}

	st, err := h.svc.GetCompletionStatus(r.Context(), callerUID)
	if err != nil {
		h.writeUserError(w, err, http.StatusBadGateway)
		return
	}

	writeCustomResponse(w, http.StatusOK, "Profile completion status fetched successfully.", toCompletionDTO(st))
}

func (h *UserHandler) writeUserError(w http.ResponseWriter, err error, upstreamStatus int) {
	switch {
	case errors.Is(err, domain.ErrUnauthorized):
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": err.Error()})
	case errors.Is(err, domain.ErrForbidden):
		writeJSON(w, http.StatusForbidden, map[string]string{"detail": err.Error()})
	case errors.Is(err, domain.ErrUserNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": err.Error()})
	case errors.Is(err, domain.ErrUserAlreadyExists):
		writeJSON(w, http.StatusConflict, map[string]string{"detail": err.Error()})
	case errors.Is(err, domain.ErrInvalidInput):
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": err.Error()})
	case errors.Is(err, domain.ErrUpstreamIdentity):
		slog.Warn("upstream identity provider error", "status", upstreamStatus, "err", err)
		msg := "identity provider unavailable"
		if upstreamStatus == http.StatusBadRequest {
			msg = "unable to update account email with identity provider"
		}
		writeJSON(w, upstreamStatus, map[string]string{"detail": msg})
	default:
		slog.Error("user handler internal error", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "internal server error"})
	}
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(payload)
}
