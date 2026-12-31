package httpadapter

import (
	"encoding/json"
	"net/http"

	"discareer.co.uk/core-api/internal/application"
	"discareer.co.uk/core-api/internal/domain"
)

type AutofillHandler struct {
	svc *application.ProfileService
}

func NewAutofillHandler(svc *application.ProfileService) *AutofillHandler {
	return &AutofillHandler{svc: svc}
}

func (h *AutofillHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/users/me/autofill-profile", withRouteTimeout(crudRouteTimeout, h.getAutofillProfile))
	mux.HandleFunc("PATCH /api/users/me/autofill-profile", withRouteTimeout(crudRouteTimeout, h.patchAutofillProfile))
}

type autofillCVItemDTO struct {
	ID          int64   `json:"id"`
	VersionName string  `json:"versionName"`
	IsDefault   bool    `json:"isDefault"`
	SourceType  string  `json:"sourceType"`
	FileURL     *string `json:"fileUrl"`
	UpdatedAt   *int64  `json:"updatedAt"`
}

type autofillProfileDTO struct {
	FirstName           string              `json:"firstName"`
	LastName            string              `json:"lastName"`
	FullName            string              `json:"fullName"`
	Email               string              `json:"email"`
	Phone               *string             `json:"phone"`
	Location            *string             `json:"location"`
	LinkedInURL         *string             `json:"linkedinUrl"`
	GitHubURL           *string             `json:"githubUrl"`
	PortfolioURL        *string             `json:"portfolioUrl"`
	CareerStage         string              `json:"careerStage"`
	WorkAuthorization   string              `json:"workAuthorization"`
	RequiresSponsorship bool                `json:"requiresSponsorship"`
	HasUKRightToWork    bool                `json:"hasUkRightToWork"`
	CVVersions          []autofillCVItemDTO `json:"cvVersions"`
}

func toAutofillDTO(a *domain.AutofillProfile) autofillProfileDTO {
	items := make([]autofillCVItemDTO, 0, len(a.CVVersions))
	for _, cv := range a.CVVersions {
		items = append(items, autofillCVItemDTO{
			ID:          cv.ID,
			VersionName: cv.VersionName,
			IsDefault:   cv.IsDefault,
			SourceType:  cv.SourceType,
			FileURL:     cv.FileURL,
			UpdatedAt:   cv.UpdatedAt,
		})
	}
	return autofillProfileDTO{
		FirstName:           a.FirstName,
		LastName:            a.LastName,
		FullName:            a.FullName,
		Email:               a.Email,
		Phone:               a.Phone,
		Location:            a.Location,
		LinkedInURL:         a.LinkedInURL,
		GitHubURL:           a.GitHubURL,
		PortfolioURL:        a.PortfolioURL,
		CareerStage:         a.CareerStage,
		WorkAuthorization:   a.WorkAuthorization,
		RequiresSponsorship: a.RequiresSponsorship,
		HasUKRightToWork:    a.HasUKRightToWork,
		CVVersions:          items,
	}
}

func (h *AutofillHandler) getAutofillProfile(w http.ResponseWriter, r *http.Request) {
	uid := r.Header.Get("X-User-Firebase-UID")
	if uid == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return
	}
	af, err := h.svc.GetAutofillProfile(r.Context(), uid)
	if err != nil {
		writeProfileError(w, err)
		return
	}
	writeCustomResponse(w, http.StatusOK, "Autofill profile fetched successfully.", toAutofillDTO(af))
}

func (h *AutofillHandler) patchAutofillProfile(w http.ResponseWriter, r *http.Request) {
	uid := r.Header.Get("X-User-Firebase-UID")
	if uid == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)

	var raw map[string]json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid request body"})
		return
	}

	var patch domain.AutofillPreferencesPatch
	if v, ok := raw["githubUrl"]; ok {
		patch.HasGitHubURL = true
		var s *string
		if err := json.Unmarshal(v, &s); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid githubUrl"})
			return
		}
		patch.GitHubURL = s
	} else if v, ok := raw["github_url"]; ok {
		patch.HasGitHubURL = true
		var s *string
		if err := json.Unmarshal(v, &s); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid github_url"})
			return
		}
		patch.GitHubURL = s
	}
	if v, ok := raw["portfolioUrl"]; ok {
		patch.HasPortfolioURL = true
		var s *string
		if err := json.Unmarshal(v, &s); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid portfolioUrl"})
			return
		}
		patch.PortfolioURL = s
	} else if v, ok := raw["portfolio_url"]; ok {
		patch.HasPortfolioURL = true
		var s *string
		if err := json.Unmarshal(v, &s); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid portfolio_url"})
			return
		}
		patch.PortfolioURL = s
	}
	if v, ok := raw["defaultCvVersionId"]; ok {
		patch.HasDefaultCVVersionID = true
		var id *int64
		if err := json.Unmarshal(v, &id); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid defaultCvVersionId"})
			return
		}
		patch.DefaultCVVersionID = id
	} else if v, ok := raw["default_cv_version_id"]; ok {
		patch.HasDefaultCVVersionID = true
		var id *int64
		if err := json.Unmarshal(v, &id); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid default_cv_version_id"})
			return
		}
		patch.DefaultCVVersionID = id
	}

	af, err := h.svc.UpdateAutofillPreferences(r.Context(), uid, patch)
	if err != nil {
		writeProfileError(w, err)
		return
	}
	writeCustomResponse(w, http.StatusOK, "Autofill preferences updated successfully.", toAutofillDTO(af))
}
