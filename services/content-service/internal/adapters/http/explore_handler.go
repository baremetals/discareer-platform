package httpadapter

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"discareer.co.uk/content-service/internal/application"
	"discareer.co.uk/content-service/internal/domain"
)

type ExploreHandler struct {
	svc *application.ExploreService
}

func NewExploreHandler(svc *application.ExploreService) *ExploreHandler {
	return &ExploreHandler{svc: svc}
}

func (h *ExploreHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/resources/explore/industries", withRouteTimeout(crudRouteTimeout, h.listIndustries))
	mux.HandleFunc("GET /api/resources/explore/industries/{industry_id}", withRouteTimeout(crudRouteTimeout, h.getIndustry))
	mux.HandleFunc("GET /api/resources/explore/career-paths", withRouteTimeout(crudRouteTimeout, h.listCareerPaths))
	mux.HandleFunc("GET /api/resources/explore/career-paths/{path_id}", withRouteTimeout(crudRouteTimeout, h.getCareerPath))
	mux.HandleFunc("GET /api/resources/explore/interests", withRouteTimeout(crudRouteTimeout, h.listInterests))
	mux.HandleFunc("GET /api/resources/explore/job-roles", withRouteTimeout(crudRouteTimeout, h.listJobRoles))
	mux.HandleFunc("GET /api/resources/explore/articles", withRouteTimeout(crudRouteTimeout, h.listArticles))
	mux.HandleFunc("GET /api/resources/explore/articles/{article_id}", withRouteTimeout(crudRouteTimeout, h.getArticle))
	mux.HandleFunc("GET /api/resources/explore/tags", withRouteTimeout(crudRouteTimeout, h.listTags))
}

type industryDTO struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type careerPathDTO struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	Category    *string `json:"category"`
}

type interestDTO struct {
	ID          int64  `json:"id"`
	Category    string `json:"category"`
	Subcategory []any  `json:"subcategory"`
}

type linkedCareerPathDTO struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type jobRoleDTO struct {
	ID                       int64               `json:"id"`
	Title                    string              `json:"title"`
	Description              string              `json:"description"`
	AverageStartingSalary    string              `json:"averageStartingSalary"`
	AverageExperiencedSalary string              `json:"averageExperiencedSalary"`
	Skills                   []string            `json:"skills"`
	RelatedCareers           []string            `json:"relatedCareers"`
	ProgressPaths            string              `json:"progressPaths"`
	EducationRequirements    []string            `json:"educationRequirements"`
	AliasTitles              []string            `json:"aliasTitles"`
	CareerPath               linkedCareerPathDTO `json:"careerPath"`
	IsBookmarked             bool                `json:"isBookmarked"`
}

type articleDTO struct {
	ID           string         `json:"id"`
	Attributes   map[string]any `json:"attributes"`
	IsBookmarked bool           `json:"isBookmarked"`
}

type articleDetailDTO struct {
	ID         string         `json:"id"`
	Attributes map[string]any `json:"attributes"`
}

type tagDTO struct {
	ID          int     `json:"id"`
	DocumentID  string  `json:"documentId"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	CreatedAt   string  `json:"createdAt"`
	UpdatedAt   string  `json:"updatedAt"`
	PublishedAt string  `json:"publishedAt"`
}

func (h *ExploreHandler) listIndustries(w http.ResponseWriter, r *http.Request) {
	filters, err := parseRequestFilters(r)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	items, total, err := h.svc.ListIndustries(r.Context(), filters)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	dtos := make([]industryDTO, 0, len(items))
	for _, it := range items {
		dtos = append(dtos, industryDTO{ID: it.ID, Name: it.Name, Description: it.Description})
	}
	writeCustomResponse(w, http.StatusOK, "Success", map[string]any{
		"items": dtos,
		"total": total,
	})
}

func (h *ExploreHandler) getIndustry(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("industry_id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid industry_id"})
		return
	}
	item, err := h.svc.GetIndustry(r.Context(), id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			writeCustomResponse(w, http.StatusNotFound, "Not Found", nil)
			return
		}
		writeDomainError(w, err)
		return
	}
	writeCustomResponse(w, http.StatusOK, "Success", industryDTO{
		ID:          item.ID,
		Name:        item.Name,
		Description: item.Description,
	})
}

func (h *ExploreHandler) listCareerPaths(w http.ResponseWriter, r *http.Request) {
	filters, err := parseRequestFilters(r)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	items, total, err := h.svc.ListCareerPaths(r.Context(), filters)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	dtos := make([]careerPathDTO, 0, len(items))
	for _, it := range items {
		dtos = append(dtos, careerPathDTO{ID: it.ID, Name: it.Name, Description: it.Description, Category: it.Category})
	}
	writeCustomResponse(w, http.StatusOK, "Success", map[string]any{
		"items": dtos,
		"total": total,
	})
}

func (h *ExploreHandler) getCareerPath(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("path_id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid path_id"})
		return
	}
	item, err := h.svc.GetCareerPath(r.Context(), id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			writeCustomResponse(w, http.StatusNotFound, "Not Found", nil)
			return
		}
		writeDomainError(w, err)
		return
	}
	writeCustomResponse(w, http.StatusOK, "Success", careerPathDTO{
		ID:          item.ID,
		Name:        item.Name,
		Description: item.Description,
		Category:    item.Category,
	})
}

func (h *ExploreHandler) listInterests(w http.ResponseWriter, r *http.Request) {
	items, err := h.svc.ListInterests(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	dtos := make([]interestDTO, 0, len(items))
	for _, it := range items {
		sub := it.Subcategory
		if sub == nil {
			sub = []any{}
		}
		dtos = append(dtos, interestDTO{ID: it.ID, Category: it.Category, Subcategory: sub})
	}
	writeCustomResponse(w, http.StatusOK, "Success", dtos)
}

func (h *ExploreHandler) listJobRoles(w http.ResponseWriter, r *http.Request) {
	filters, err := parseRequestFilters(r)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	items, page, limit, totalPages, totalItems, err := h.svc.ListJobRoles(r.Context(), filters)
	if err != nil {
		writeDomainError(w, err)
		return
	}

	dtos := make([]jobRoleDTO, 0, len(items))
	for _, jr := range items {
		cpDesc := ""
		if jr.CareerPath.Description != nil {
			cpDesc = *jr.CareerPath.Description
		}
		dtos = append(dtos, jobRoleDTO{
			ID:                       jr.ID,
			Title:                    jr.Title,
			Description:              jr.Description,
			AverageStartingSalary:    jr.AverageStartingSalary,
			AverageExperiencedSalary: jr.AverageExperiencedSalary,
			Skills:                   jr.Skills,
			RelatedCareers:           jr.RelatedCareers,
			ProgressPaths:            jr.ProgressPaths,
			EducationRequirements:    jr.EducationRequirements,
			AliasTitles:              jr.AliasTitles,
			CareerPath: linkedCareerPathDTO{
				ID:          jr.CareerPath.ID,
				Name:        jr.CareerPath.Name,
				Description: cpDesc,
			},
			IsBookmarked: jr.IsBookmarked,
		})
	}

	writeCustomResponse(w, http.StatusOK, "Job roles fetched successfully.", map[string]any{
		"items": dtos,
		"meta": map[string]int{
			"page":       page,
			"limit":      limit,
			"totalPages": totalPages,
			"totalItems": totalItems,
		},
	})
}

// extractOptionalVerifiedUID enforces anti-spoofing on optional-JWT routes (Appraisal #2):
// Envoy jwt.optional=true rejects any invalid Bearer token with 401 and overwrites X-User-Firebase-UID
// only when a valid JWT is presented. Requiring a non-empty Bearer Authorization header ensures
// a client sending a spoofed X-User-Firebase-UID with no Authorization header is treated as anonymous.
func extractOptionalVerifiedUID(r *http.Request) string {
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(authHeader) <= 7 || !strings.EqualFold(authHeader[:7], "Bearer ") || strings.TrimSpace(authHeader[7:]) == "" {
		return ""
	}
	return strings.TrimSpace(r.Header.Get("X-User-Firebase-UID"))
}

func (h *ExploreHandler) listArticles(w http.ResponseWriter, r *http.Request) {
	page, limit, err := parsePageLimit(r, domain.DefaultLimit)
	if err != nil {
		writeDomainError(w, err)
		return
	}

	callerUID := extractOptionalVerifiedUID(r)
	articlePage, err := h.svc.ListArticles(r.Context(), page, limit, callerUID)
	if err != nil {
		writeDomainError(w, err)
		return
	}

	dtos := make([]articleDTO, 0, len(articlePage.Data))
	for _, a := range articlePage.Data {
		attrs := a.Attributes
		if attrs == nil {
			attrs = map[string]any{}
		}
		dtos = append(dtos, articleDTO{
			ID:           a.ID,
			Attributes:   attrs,
			IsBookmarked: a.IsBookmarked,
		})
	}

	writeCustomResponse(w, http.StatusOK, "Success", map[string]any{
		"data": dtos,
		"meta": map[string]any{
			"pagination": map[string]int{
				"page":      articlePage.Page,
				"pageSize":  articlePage.PageSize,
				"pageCount": articlePage.PageCount,
				"total":     articlePage.Total,
			},
		},
	})
}

func (h *ExploreHandler) getArticle(w http.ResponseWriter, r *http.Request) {
	articleID := r.PathValue("article_id")
	art, err := h.svc.GetArticle(r.Context(), articleID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			writeCustomResponse(w, http.StatusNotFound, "Not Found", map[string]any{"data": nil})
			return
		}
		writeDomainError(w, err)
		return
	}
	attrs := art.Attributes
	if attrs == nil {
		attrs = map[string]any{}
	}
	writeCustomResponse(w, http.StatusOK, "Success", map[string]any{
		"data": articleDetailDTO{
			ID:         art.ID,
			Attributes: attrs,
		},
	})
}

func (h *ExploreHandler) listTags(w http.ResponseWriter, r *http.Request) {
	page, limit, err := parsePageLimit(r, domain.DefaultLimit)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	tagPage, err := h.svc.ListTags(r.Context(), page, limit)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	dtos := make([]tagDTO, 0, len(tagPage.Data))
	for _, t := range tagPage.Data {
		dtos = append(dtos, tagDTO{
			ID:          t.ID,
			DocumentID:  t.DocumentID,
			Name:        t.Name,
			Description: t.Description,
			CreatedAt:   t.CreatedAt,
			UpdatedAt:   t.UpdatedAt,
			PublishedAt: t.PublishedAt,
		})
	}
	writeCustomResponse(w, http.StatusOK, "Success", map[string]any{
		"data": dtos,
		"meta": map[string]any{
			"pagination": map[string]int{
				"total": tagPage.Total,
			},
		},
	})
}

func writeDomainError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrUnauthorized):
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
	case errors.Is(err, domain.ErrForbidden):
		writeJSON(w, http.StatusForbidden, map[string]string{"detail": "forbidden"})
	case errors.Is(err, domain.ErrInvalidInput):
		var verr *domain.ValidationError
		msg := "invalid request"
		if errors.As(err, &verr) {
			msg = verr.Error()
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": msg})
	case errors.Is(err, domain.ErrNotFound), errors.Is(err, domain.ErrUserNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": "resource not found"})
	case errors.Is(err, domain.ErrAlreadyBookmarked):
		writeJSON(w, http.StatusConflict, map[string]string{"detail": "Item already bookmarked"})
	case errors.Is(err, domain.ErrUpstreamUnavailable):
		slog.Error("upstream dependency error", "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"detail": "upstream service unavailable"})
	default:
		slog.Error("content-service internal error", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "internal server error"})
	}
}
