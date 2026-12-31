package httpadapter

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"discareer.co.uk/core-api/internal/application"
	"discareer.co.uk/core-api/internal/domain"
)

const (
	crudRouteTimeout = 10 * time.Second
	aiRouteTimeout   = 45 * time.Second
)

func withRouteTimeout(d time.Duration, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), d)
		defer cancel()
		next(w, r.WithContext(ctx))
	}
}

type ProfileHandler struct {
	svc *application.ProfileService
}

func NewProfileHandler(svc *application.ProfileService) *ProfileHandler {
	return &ProfileHandler{svc: svc}
}

func (h *ProfileHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/profile/master", withRouteTimeout(crudRouteTimeout, h.getMasterProfile))
	mux.HandleFunc("POST /api/profile/master", withRouteTimeout(crudRouteTimeout, h.createMasterProfile))
	mux.HandleFunc("PUT /api/profile/master", withRouteTimeout(crudRouteTimeout, h.updateMasterProfile))

	mux.HandleFunc("GET /api/profile/versions", withRouteTimeout(crudRouteTimeout, h.listCVVersions))
	mux.HandleFunc("POST /api/profile/versions", withRouteTimeout(crudRouteTimeout, h.createCVVersion))
	mux.HandleFunc("POST /api/profile/versions/upload", withRouteTimeout(crudRouteTimeout, h.createCVVersionFromUpload))
	mux.HandleFunc("POST /api/profile/versions/upload-free", withRouteTimeout(crudRouteTimeout, h.createCVVersionFromFreeUpload))
	mux.HandleFunc("POST /api/profile/versions/section/rewrite", withRouteTimeout(aiRouteTimeout, h.rewriteCVSection))
	mux.HandleFunc("GET /api/profile/versions/{versionId}", withRouteTimeout(crudRouteTimeout, h.getCVVersion))
	mux.HandleFunc("PUT /api/profile/versions/{versionId}", withRouteTimeout(crudRouteTimeout, h.updateCVVersion))
	mux.HandleFunc("DELETE /api/profile/versions/{versionId}", withRouteTimeout(crudRouteTimeout, h.deleteCVVersion))

	mux.HandleFunc("POST /api/profile/parse-cv", withRouteTimeout(aiRouteTimeout, h.parseCVText))
	mux.HandleFunc("POST /api/profile/parse-cv-file", withRouteTimeout(aiRouteTimeout, h.parseCVFile))
}

type workExperienceDTO struct {
	ID             int64   `json:"id,omitempty"`
	CompanyName    string  `json:"companyName"`
	JobTitle       string  `json:"jobTitle"`
	StartDate      *string `json:"startDate,omitempty"`
	EndDate        *string `json:"endDate,omitempty"`
	EmploymentType *string `json:"employmentType,omitempty"`
	Location       *string `json:"location,omitempty"`
	LocationType   *string `json:"locationType,omitempty"`
	IsCurrentRole  bool    `json:"isCurrentRole"`
	Achievements   *string `json:"achievements,omitempty"`
}

type educationHistoryInputDTO struct {
	ID                  int64   `json:"id,omitempty"`
	InstitutionName     string  `json:"institutionName"`
	Degree              string  `json:"degree"`
	FieldOfStudy        *string `json:"fieldOfStudy,omitempty"`
	StartDate           *string `json:"startDate,omitempty"`
	EndDate             *string `json:"endDate,omitempty"`
	Location            *string `json:"location,omitempty"`
	IsCurrentlyStudying bool    `json:"isCurrentlyStudying"`
	Grade               *string `json:"grade,omitempty"`
	Description         *string `json:"description,omitempty"`
	Achievements        *string `json:"achievements,omitempty"` // legacy Pydantic alias on EducationHistoryBase
}

type educationHistoryOutputDTO struct {
	ID                  int64   `json:"id,omitempty"`
	InstitutionName     string  `json:"institutionName"`
	Degree              string  `json:"degree"`
	FieldOfStudy        *string `json:"fieldOfStudy,omitempty"`
	StartDate           *string `json:"startDate,omitempty"`
	EndDate             *string `json:"endDate,omitempty"`
	Location            *string `json:"location,omitempty"`
	IsCurrentlyStudying bool    `json:"isCurrentlyStudying"`
	Grade               *string `json:"grade,omitempty"`
	Description         *string `json:"description,omitempty"`
}

type customSectionDTO struct {
	Title   string `json:"title"`
	Content string `json:"content"`
}

type profilePayloadInput struct {
	Email                string                     `json:"email"`
	FullName             *string                    `json:"fullName"`
	PhoneNumber          *string                    `json:"phoneNumber"`
	LinkedInURL          *string                    `json:"linkedinUrl"`
	ProfessionalURL      *string                    `json:"professionalUrl"`
	ProfessionalSummary  *string                    `json:"professionalSummary"`
	Skills               []string                   `json:"skills"`
	Location             *string                    `json:"location"`
	CareerStage          *string                    `json:"careerStage"`
	WorkAuthorization    *string                    `json:"workAuthorization"`
	TargetGraduationYear *int                       `json:"targetGraduationYear"`
	DegreeSubject        *string                    `json:"degreeSubject"`
	WorkExperiences      []workExperienceDTO        `json:"workExperiences"`
	EducationHistory     []educationHistoryInputDTO `json:"educationHistory"`
}

type userProfileDTO struct {
	ID                   int64                       `json:"id"`
	Email                string                      `json:"email,omitempty"`
	UserID               int64                       `json:"userId"`
	FullName             *string                     `json:"fullName,omitempty"`
	PhoneNumber          *string                     `json:"phoneNumber,omitempty"`
	LinkedInURL          *string                     `json:"linkedinUrl,omitempty"`
	ProfessionalURL      *string                     `json:"professionalUrl,omitempty"`
	ProfessionalSummary  *string                     `json:"professionalSummary,omitempty"`
	Skills               []string                    `json:"skills"`
	WorkExperiences      []workExperienceDTO         `json:"workExperiences"`
	EducationHistory     []educationHistoryOutputDTO `json:"educationHistory"`
	Location             *string                     `json:"location,omitempty"`
	CareerStage          *string                     `json:"careerStage,omitempty"`
	WorkAuthorization    *string                     `json:"workAuthorization,omitempty"`
	TargetGraduationYear *int                        `json:"targetGraduationYear,omitempty"`
	DegreeSubject        *string                     `json:"degreeSubject,omitempty"`
	IsProfileComplete    bool                        `json:"isProfileComplete"`
}

type cvVersionDTO struct {
	ID                  int64                       `json:"id"`
	ProfileID           int64                       `json:"profileId"`
	VersionName         string                      `json:"versionName"`
	ShareableLinkID     string                      `json:"shareableLinkId"`
	UpdatedAt           int64                       `json:"updatedAt"`
	CreatedAt           int64                       `json:"createdAt"`
	Email               *string                     `json:"email,omitempty"`
	FullName            *string                     `json:"fullName,omitempty"`
	PhoneNumber         *string                     `json:"phoneNumber,omitempty"`
	Location            *string                     `json:"location,omitempty"`
	LinkedInURL         *string                     `json:"linkedinUrl,omitempty"`
	ProfessionalURL     *string                     `json:"professionalUrl,omitempty"`
	ProfessionalSummary *string                     `json:"professionalSummary,omitempty"`
	Skills              []string                    `json:"skills"`
	WorkExperiences     []workExperienceDTO         `json:"workExperiences"`
	EducationHistory    []educationHistoryOutputDTO `json:"educationHistory"`
	CustomSections      []customSectionDTO          `json:"customSections"`
	EditorContent       *string                     `json:"editorContent,omitempty"`
	SourceType          string                      `json:"sourceType"`
	FileURL             *string                     `json:"fileUrl,omitempty"`
}

type parsedWorkDTO struct {
	CompanyName    *string `json:"companyName,omitempty"`
	JobTitle       *string `json:"jobTitle,omitempty"`
	StartDate      *string `json:"startDate,omitempty"`
	EndDate        *string `json:"endDate,omitempty"`
	EmploymentType *string `json:"employmentType,omitempty"`
	Location       *string `json:"location,omitempty"`
	LocationType   *string `json:"locationType,omitempty"`
	IsCurrentRole  *bool   `json:"isCurrentRole,omitempty"`
	Achievements   *string `json:"achievements,omitempty"`
}

type parsedEduDTO struct {
	InstitutionName     *string `json:"institutionName,omitempty"`
	Degree              *string `json:"degree,omitempty"`
	FieldOfStudy        *string `json:"fieldOfStudy,omitempty"`
	StartDate           *string `json:"startDate,omitempty"`
	EndDate             *string `json:"endDate,omitempty"`
	Location            *string `json:"location,omitempty"`
	IsCurrentlyStudying *bool   `json:"isCurrentlyStudying,omitempty"`
	Grade               *string `json:"grade,omitempty"`
	Description         *string `json:"description,omitempty"`
}

type parsedCVDTO struct {
	FullName            *string         `json:"fullName,omitempty"`
	Email               *string         `json:"email,omitempty"`
	PhoneNumber         *string         `json:"phoneNumber,omitempty"`
	LinkedInURL         *string         `json:"linkedinUrl,omitempty"`
	ProfessionalURL     *string         `json:"professionalUrl,omitempty"`
	ProfessionalSummary *string         `json:"professionalSummary,omitempty"`
	Skills              []string        `json:"skills"`
	Location            *string         `json:"location,omitempty"`
	WorkExperiences     []parsedWorkDTO `json:"workExperiences"`
	EducationHistory    []parsedEduDTO  `json:"educationHistory"`
}

func emptyStrPtrToNil(s *string) *string {
	if s == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*s)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

func toDomainProfile(in profilePayloadInput) *domain.UserProfile {
	skills := in.Skills
	if skills == nil {
		skills = []string{}
	}
	works := make([]domain.WorkExperience, 0, len(in.WorkExperiences))
	for _, w := range in.WorkExperiences {
		works = append(works, domain.WorkExperience{
			ID:             w.ID,
			CompanyName:    w.CompanyName,
			JobTitle:       w.JobTitle,
			StartDate:      emptyStrPtrToNil(w.StartDate),
			EndDate:        emptyStrPtrToNil(w.EndDate),
			EmploymentType: emptyStrPtrToNil(w.EmploymentType),
			Location:       emptyStrPtrToNil(w.Location),
			LocationType:   emptyStrPtrToNil(w.LocationType),
			IsCurrentRole:  w.IsCurrentRole,
			Achievements:   w.Achievements,
		})
	}
	edus := make([]domain.EducationHistory, 0, len(in.EducationHistory))
	for _, e := range in.EducationHistory {
		desc := e.Description
		if desc == nil {
			desc = e.Achievements // support legacy EducationHistoryBase alias="achievements"
		}
		grade := ""
		if e.Grade != nil {
			grade = strings.TrimSpace(*e.Grade)
		}
		edus = append(edus, domain.EducationHistory{
			ID:                  e.ID,
			InstitutionName:     e.InstitutionName,
			Degree:              e.Degree,
			FieldOfStudy:        emptyStrPtrToNil(e.FieldOfStudy),
			StartDate:           emptyStrPtrToNil(e.StartDate),
			EndDate:             emptyStrPtrToNil(e.EndDate),
			Location:            emptyStrPtrToNil(e.Location),
			IsCurrentlyStudying: e.IsCurrentlyStudying,
			Grade:               grade,
			Description:         desc,
		})
	}
	return &domain.UserProfile{
		Email:                in.Email,
		FullName:             emptyStrPtrToNil(in.FullName),
		PhoneNumber:          emptyStrPtrToNil(in.PhoneNumber),
		LinkedInURL:          emptyStrPtrToNil(in.LinkedInURL),
		ProfessionalURL:      emptyStrPtrToNil(in.ProfessionalURL),
		ProfessionalSummary:  emptyStrPtrToNil(in.ProfessionalSummary),
		Skills:               skills,
		Location:             emptyStrPtrToNil(in.Location),
		CareerStage:          emptyStrPtrToNil(in.CareerStage),
		WorkAuthorization:    emptyStrPtrToNil(in.WorkAuthorization),
		TargetGraduationYear: in.TargetGraduationYear,
		DegreeSubject:        emptyStrPtrToNil(in.DegreeSubject),
		WorkExperiences:      works,
		EducationHistory:     edus,
	}
}

func toWorkDTOs(items []domain.WorkExperience) []workExperienceDTO {
	out := make([]workExperienceDTO, 0, len(items))
	for _, w := range items {
		out = append(out, workExperienceDTO{
			ID:             w.ID,
			CompanyName:    w.CompanyName,
			JobTitle:       w.JobTitle,
			StartDate:      w.StartDate,
			EndDate:        w.EndDate,
			EmploymentType: w.EmploymentType,
			Location:       w.Location,
			LocationType:   w.LocationType,
			IsCurrentRole:  w.IsCurrentRole,
			Achievements:   w.Achievements,
		})
	}
	return out
}

func toEduDTOs(items []domain.EducationHistory) []educationHistoryOutputDTO {
	out := make([]educationHistoryOutputDTO, 0, len(items))
	for _, e := range items {
		var gradePtr *string
		if strings.TrimSpace(e.Grade) != "" {
			g := e.Grade
			gradePtr = &g
		}
		out = append(out, educationHistoryOutputDTO{
			ID:                  e.ID,
			InstitutionName:     e.InstitutionName,
			Degree:              e.Degree,
			FieldOfStudy:        e.FieldOfStudy,
			StartDate:           e.StartDate,
			EndDate:             e.EndDate,
			Location:            e.Location,
			IsCurrentlyStudying: e.IsCurrentlyStudying,
			Grade:               gradePtr,
			Description:         e.Description,
		})
	}
	return out
}

func toProfileDTO(p *domain.UserProfile) userProfileDTO {
	skills := p.Skills
	if skills == nil {
		skills = []string{}
	}
	return userProfileDTO{
		ID:                   p.ID,
		Email:                p.Email,
		UserID:               p.UserID,
		FullName:             p.FullName,
		PhoneNumber:          p.PhoneNumber,
		LinkedInURL:          p.LinkedInURL,
		ProfessionalURL:      p.ProfessionalURL,
		ProfessionalSummary:  p.ProfessionalSummary,
		Skills:               skills,
		WorkExperiences:      toWorkDTOs(p.WorkExperiences),
		EducationHistory:     toEduDTOs(p.EducationHistory),
		Location:             p.Location,
		CareerStage:          p.CareerStage,
		WorkAuthorization:    p.WorkAuthorization,
		TargetGraduationYear: p.TargetGraduationYear,
		DegreeSubject:        p.DegreeSubject,
		IsProfileComplete:    domain.IsProfileComplete(p),
	}
}

func toCVVersionDTO(c *domain.CVVersion) cvVersionDTO {
	skills := c.Skills
	if skills == nil {
		skills = []string{}
	}
	custom := make([]customSectionDTO, 0, len(c.CustomSections))
	for _, cs := range c.CustomSections {
		custom = append(custom, customSectionDTO{Title: cs.Title, Content: cs.Content})
	}
	return cvVersionDTO{
		ID:                  c.ID,
		ProfileID:           c.ProfileID,
		VersionName:         c.VersionName,
		ShareableLinkID:     c.ShareableLinkID,
		UpdatedAt:           c.UpdatedAt,
		CreatedAt:           c.CreatedAt,
		Email:               c.Email,
		FullName:            c.FullName,
		PhoneNumber:         c.PhoneNumber,
		Location:            c.Location,
		LinkedInURL:         c.LinkedInURL,
		ProfessionalURL:     c.ProfessionalURL,
		ProfessionalSummary: c.ProfessionalSummary,
		Skills:              skills,
		WorkExperiences:     toWorkDTOs(c.WorkExperiences),
		EducationHistory:    toEduDTOs(c.EducationHistory),
		CustomSections:      custom,
		EditorContent:       c.EditorContent,
		SourceType:          c.SourceType,
		FileURL:             c.FileURL,
	}
}

func toParsedCVDTO(r *domain.CVParsedResult) parsedCVDTO {
	skills := r.Skills
	if skills == nil {
		skills = []string{}
	}
	works := make([]parsedWorkDTO, 0, len(r.WorkExperiences))
	for _, w := range r.WorkExperiences {
		works = append(works, parsedWorkDTO{
			CompanyName:    w.CompanyName,
			JobTitle:       w.JobTitle,
			StartDate:      w.StartDate,
			EndDate:        w.EndDate,
			EmploymentType: w.EmploymentType,
			Location:       w.Location,
			LocationType:   w.LocationType,
			IsCurrentRole:  w.IsCurrentRole,
			Achievements:   w.Achievements,
		})
	}
	edus := make([]parsedEduDTO, 0, len(r.EducationHistory))
	for _, e := range r.EducationHistory {
		edus = append(edus, parsedEduDTO{
			InstitutionName:     e.InstitutionName,
			Degree:              e.Degree,
			FieldOfStudy:        e.FieldOfStudy,
			StartDate:           e.StartDate,
			EndDate:             e.EndDate,
			Location:            e.Location,
			IsCurrentlyStudying: e.IsCurrentlyStudying,
			Grade:               e.Grade,
			Description:         e.Description,
		})
	}
	return parsedCVDTO{
		FullName:            r.FullName,
		Email:               r.Email,
		PhoneNumber:         r.PhoneNumber,
		LinkedInURL:         r.LinkedInURL,
		ProfessionalURL:     r.ProfessionalURL,
		ProfessionalSummary: r.ProfessionalSummary,
		Skills:              skills,
		Location:            r.Location,
		WorkExperiences:     works,
		EducationHistory:    edus,
	}
}

func (h *ProfileHandler) getMasterProfile(w http.ResponseWriter, r *http.Request) {
	uid := r.Header.Get("X-User-Firebase-UID")
	if uid == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return
	}
	p, err := h.svc.GetMasterProfile(r.Context(), uid)
	if err != nil {
		writeProfileError(w, err)
		return
	}
	writeCustomResponse(w, http.StatusOK, "Master profile retrieved successfully.", toProfileDTO(p))
}

func (h *ProfileHandler) createMasterProfile(w http.ResponseWriter, r *http.Request) {
	uid := r.Header.Get("X-User-Firebase-UID")
	if uid == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var body profilePayloadInput
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid request body"})
		return
	}
	p, err := h.svc.CreateMasterProfile(r.Context(), uid, toDomainProfile(body))
	if err != nil {
		writeProfileError(w, err)
		return
	}
	writeCustomResponse(w, http.StatusCreated, "Master profile created successfully.", toProfileDTO(p))
}

func (h *ProfileHandler) updateMasterProfile(w http.ResponseWriter, r *http.Request) {
	uid := r.Header.Get("X-User-Firebase-UID")
	if uid == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var body profilePayloadInput
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid request body"})
		return
	}
	p, err := h.svc.UpdateMasterProfile(r.Context(), uid, toDomainProfile(body))
	if err != nil {
		writeProfileError(w, err)
		return
	}
	writeCustomResponse(w, http.StatusAccepted, "Master profile updated successfully.", toProfileDTO(p))
}

func (h *ProfileHandler) listCVVersions(w http.ResponseWriter, r *http.Request) {
	uid := r.Header.Get("X-User-Firebase-UID")
	if uid == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return
	}
	versions, complete, err := h.svc.ListCVVersions(r.Context(), uid)
	if err != nil {
		writeProfileError(w, err)
		return
	}
	dtos := make([]cvVersionDTO, 0, len(versions))
	for i := range versions {
		dtos = append(dtos, toCVVersionDTO(&versions[i]))
	}
	msg := "CV versions retrieved successfully."
	if !complete {
		msg = "PROFILE_INCOMPLETE_REDIRECT"
	}
	writeCustomResponse(w, http.StatusOK, msg, dtos)
}

func (h *ProfileHandler) createCVVersion(w http.ResponseWriter, r *http.Request) {
	uid := r.Header.Get("X-User-Firebase-UID")
	if uid == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var body struct {
		VersionName string `json:"versionName"`
		Email       string `json:"email"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid request body"})
		return
	}
	cv, err := h.svc.CreateCVVersion(r.Context(), uid, body.VersionName, body.Email)
	if err != nil {
		writeProfileError(w, err)
		return
	}
	writeCustomResponse(w, http.StatusCreated, "CV version created successfully.", toCVVersionDTO(cv))
}

func (h *ProfileHandler) getCVVersion(w http.ResponseWriter, r *http.Request) {
	uid := r.Header.Get("X-User-Firebase-UID")
	if uid == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("versionId"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid versionId"})
		return
	}
	cv, err := h.svc.GetCVVersion(r.Context(), uid, id)
	if err != nil {
		writeProfileError(w, err)
		return
	}
	writeCustomResponse(w, http.StatusOK, "CV version retrieved successfully.", toCVVersionDTO(cv))
}

func (h *ProfileHandler) updateCVVersion(w http.ResponseWriter, r *http.Request) {
	uid := r.Header.Get("X-User-Firebase-UID")
	if uid == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("versionId"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid versionId"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var body struct {
		VersionName         *string                     `json:"versionName"`
		Email               *string                     `json:"email"`
		FullName            *string                     `json:"fullName"`
		PhoneNumber         *string                     `json:"phoneNumber"`
		LinkedInURL         *string                     `json:"linkedinUrl"`
		ProfessionalURL     *string                     `json:"professionalUrl"`
		Location            *string                     `json:"location"`
		ProfessionalSummary *string                     `json:"professionalSummary"`
		Skills              *[]string                   `json:"skills"`
		WorkExperiences     *[]workExperienceDTO        `json:"workExperiences"`
		EducationHistory    *[]educationHistoryInputDTO `json:"educationHistory"`
		CustomSections      *[]customSectionDTO         `json:"customSections"`
		EditorContent       *string                     `json:"editorContent"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid request body"})
		return
	}
	patch := domain.CVVersionPatch{
		VersionName:         body.VersionName,
		Email:               body.Email,
		FullName:            body.FullName,
		PhoneNumber:         body.PhoneNumber,
		LinkedInURL:         body.LinkedInURL,
		ProfessionalURL:     body.ProfessionalURL,
		Location:            body.Location,
		ProfessionalSummary: body.ProfessionalSummary,
		Skills:              body.Skills,
		EditorContent:       body.EditorContent,
	}
	if body.WorkExperiences != nil {
		items := make([]domain.WorkExperience, 0, len(*body.WorkExperiences))
		for _, w := range *body.WorkExperiences {
			items = append(items, domain.WorkExperience{
				ID:             w.ID,
				CompanyName:    w.CompanyName,
				JobTitle:       w.JobTitle,
				StartDate:      emptyStrPtrToNil(w.StartDate),
				EndDate:        emptyStrPtrToNil(w.EndDate),
				EmploymentType: emptyStrPtrToNil(w.EmploymentType),
				Location:       emptyStrPtrToNil(w.Location),
				LocationType:   emptyStrPtrToNil(w.LocationType),
				IsCurrentRole:  w.IsCurrentRole,
				Achievements:   w.Achievements,
			})
		}
		patch.WorkExperiences = &items
	}
	if body.EducationHistory != nil {
		items := make([]domain.EducationHistory, 0, len(*body.EducationHistory))
		for _, e := range *body.EducationHistory {
			desc := e.Description
			if desc == nil {
				desc = e.Achievements
			}
			grade := ""
			if e.Grade != nil {
				grade = strings.TrimSpace(*e.Grade)
			}
			items = append(items, domain.EducationHistory{
				ID:                  e.ID,
				InstitutionName:     e.InstitutionName,
				Degree:              e.Degree,
				FieldOfStudy:        emptyStrPtrToNil(e.FieldOfStudy),
				StartDate:           emptyStrPtrToNil(e.StartDate),
				EndDate:             emptyStrPtrToNil(e.EndDate),
				Location:            emptyStrPtrToNil(e.Location),
				IsCurrentlyStudying: e.IsCurrentlyStudying,
				Grade:               grade,
				Description:         desc,
			})
		}
		patch.EducationHistory = &items
	}
	if body.CustomSections != nil {
		items := make([]domain.CustomSection, 0, len(*body.CustomSections))
		for _, cs := range *body.CustomSections {
			items = append(items, domain.CustomSection{Title: cs.Title, Content: cs.Content})
		}
		patch.CustomSections = &items
	}

	cv, err := h.svc.UpdateCVVersion(r.Context(), uid, id, patch)
	if err != nil {
		writeProfileError(w, err)
		return
	}
	writeCustomResponse(w, http.StatusAccepted, "CV version updated successfully.", toCVVersionDTO(cv))
}

func (h *ProfileHandler) deleteCVVersion(w http.ResponseWriter, r *http.Request) {
	uid := r.Header.Get("X-User-Firebase-UID")
	if uid == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("versionId"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid versionId"})
		return
	}
	if err := h.svc.DeleteCVVersion(r.Context(), uid, id); err != nil {
		writeProfileError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *ProfileHandler) createCVVersionFromUpload(w http.ResponseWriter, r *http.Request) {
	h.handleUpload(w, r, false)
}

func (h *ProfileHandler) createCVVersionFromFreeUpload(w http.ResponseWriter, r *http.Request) {
	h.handleUpload(w, r, true)
}

func (h *ProfileHandler) handleUpload(w http.ResponseWriter, r *http.Request, free bool) {
	uid := r.Header.Get("X-User-Firebase-UID")
	if uid == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var body struct {
		VersionName string `json:"versionName"`
		FileURL     string `json:"fileUrl"`
		FilePath    string `json:"filePath"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid request body"})
		return
	}
	var (
		cv  *domain.CVVersion
		err error
	)
	if free {
		cv, err = h.svc.CreateCVVersionFromFreeUpload(r.Context(), uid, body.VersionName, body.FileURL, body.FilePath)
	} else {
		cv, err = h.svc.CreateCVVersionFromUpload(r.Context(), uid, body.VersionName, body.FileURL, body.FilePath)
	}
	if err != nil {
		writeProfileError(w, err)
		return
	}
	writeCustomResponse(w, http.StatusCreated, "CV version uploaded successfully.", toCVVersionDTO(cv))
}

func (h *ProfileHandler) parseCVText(w http.ResponseWriter, r *http.Request) {
	uid := r.Header.Get("X-User-Firebase-UID")
	if uid == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var body struct {
		CVText string `json:"cvText"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid request body"})
		return
	}
	parsed, err := h.svc.ParseCVText(r.Context(), uid, body.CVText)
	if err != nil {
		writeProfileError(w, err)
		return
	}
	writeCustomResponse(w, http.StatusOK, "CV parsed successfully.", toParsedCVDTO(parsed))
}

func (h *ProfileHandler) parseCVFile(w http.ResponseWriter, r *http.Request) {
	uid := r.Header.Get("X-User-Firebase-UID")
	if uid == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var body struct {
		Path        string `json:"path"`
		ContentType string `json:"contentType"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid request body"})
		return
	}
	parsed, err := h.svc.ParseCVFile(r.Context(), uid, body.Path, body.ContentType)
	if err != nil {
		writeProfileError(w, err)
		return
	}
	writeCustomResponse(w, http.StatusOK, "CV file parsed successfully.", toParsedCVDTO(parsed))
}

func (h *ProfileHandler) rewriteCVSection(w http.ResponseWriter, r *http.Request) {
	uid := r.Header.Get("X-User-Firebase-UID")
	if uid == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var body struct {
		FullCVContext string `json:"fullCvContext"`
		TargetText    string `json:"targetText"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid request body"})
		return
	}
	rewritten, err := h.svc.RewriteCVSection(r.Context(), uid, body.FullCVContext, body.TargetText)
	if err != nil {
		writeProfileError(w, err)
		return
	}
	writeCustomResponse(w, http.StatusOK, "CV section rewritten successfully.", map[string]string{
		"rewrittenText": rewritten,
	})
}

func writeProfileError(w http.ResponseWriter, err error) {
	var entErr *domain.EntitlementError
	switch {
	case errors.Is(err, domain.ErrUnauthorized):
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
	case errors.As(err, &entErr):
		w.Header().Set("X-Upgrade-Required", "true")
		writeJSON(w, http.StatusForbidden, map[string]string{"detail": entErr.Message})
	case errors.Is(err, domain.ErrEntitlementDenied):
		w.Header().Set("X-Upgrade-Required", "true")
		writeJSON(w, http.StatusForbidden, map[string]string{"detail": "upgrade required"})
	case errors.Is(err, domain.ErrForbidden):
		writeJSON(w, http.StatusForbidden, map[string]string{"detail": "forbidden"})
	case errors.Is(err, domain.ErrProfileNotFound),
		errors.Is(err, domain.ErrCVVersionNotFound),
		errors.Is(err, domain.ErrUserNotFound),
		errors.Is(err, domain.ErrFileNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": err.Error()})
	case errors.Is(err, domain.ErrFreeUploadUsed):
		writeJSON(w, http.StatusConflict, map[string]string{"detail": err.Error()})
	case errors.Is(err, domain.ErrProfileAlreadyExists),
		errors.Is(err, domain.ErrInvalidInput),
		errors.Is(err, domain.ErrUnsupportedMediaType):
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": err.Error()})
	case errors.Is(err, domain.ErrFileTooLarge):
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"detail": err.Error()})
	case errors.Is(err, domain.ErrAIRateLimited):
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"detail": "AI service rate limit exceeded; please retry shortly"})
	case errors.Is(err, domain.ErrAIUnavailable):
		slog.Warn("ai-gateway unavailable", "err", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"detail": "AI service is currently unavailable"})
	case errors.Is(err, domain.ErrUpstreamAI):
		slog.Error("upstream ai-gateway error", "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"detail": "AI processing failed"})
	case errors.Is(err, domain.ErrUpstreamBilling):
		slog.Error("upstream billing-service error", "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"detail": "billing service unavailable"})
	default:
		slog.Error("profile handler internal error", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "internal server error"})
	}
}
