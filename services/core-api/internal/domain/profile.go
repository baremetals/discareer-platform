package domain

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"strings"
)

const (
	CVSourceProfile = "PROFILE"
	CVSourceUpload  = "UPLOAD"

	CareerStageSchoolLeaver        = "school_leaver"
	CareerStageUniStudent          = "uni_student"
	CareerStageRecentGraduate      = "recent_graduate"
	CareerStageWorkingProfessional = "working_professional"
	CareerStageCareerChanger       = "career_changer"

	WorkAuthUKCitizenSettled    = "uk_citizen_settled"
	WorkAuthStudentVisa         = "student_visa"
	WorkAuthGraduateRoute       = "graduate_route"
	WorkAuthSkilledWorkerNeeded = "skilled_worker_needed"
	WorkAuthOther               = "other"

	FeatureCVVersions   = "cv_versions"
	FeatureCVAIRewrite  = "cv_ai_rewrite"
	FeatureCVFileUpload = "cv_file_upload"

	MaxCVFileBytes           = 10 << 20 // 10 MiB (matches ADR 005)
	MaxDOCXDecompressedBytes = 15 << 20 // 15 MiB zip-bomb protection
	MinCVTextRunes           = 100
	MaxCVTextRunes           = 15000
	MIMEApplicationPDF       = "application/pdf"
	MIMEApplicationDOCX      = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	MIMEImagePNG             = "image/png"
	MIMEImageJPEG            = "image/jpeg"
	MIMEImageWEBP            = "image/webp"
)

var (
	ErrProfileNotFound      = errors.New("master profile not found")
	ErrProfileAlreadyExists = errors.New("user already has a master profile")
	ErrCVVersionNotFound    = errors.New("cv version not found")
	ErrFreeUploadUsed       = errors.New("you have already used your one free CV upload")
	ErrEntitlementDenied    = errors.New("entitlement denied")
	ErrFileNotFound         = errors.New("file not found")
	ErrFileTooLarge         = errors.New("file exceeds maximum allowed size")
	ErrUnsupportedMediaType = errors.New("unsupported file content type")
	ErrUpstreamAI           = errors.New("ai service error")
	ErrAIRateLimited        = errors.New("ai rate limit exceeded")
	ErrAIUnavailable        = errors.New("ai service currently unavailable")
	ErrUpstreamBilling      = errors.New("billing service unavailable")
)

type EntitlementError struct {
	Feature string
	Message string
}

func (e *EntitlementError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func (e *EntitlementError) Unwrap() error { return ErrEntitlementDenied }

type WorkExperience struct {
	ID             int64   `json:"id,omitempty"`
	ProfileID      int64   `json:"-"`
	CompanyName    string  `json:"company_name"`
	JobTitle       string  `json:"job_title"`
	StartDate      *string `json:"start_date,omitempty"`
	EndDate        *string `json:"end_date,omitempty"`
	EmploymentType *string `json:"employment_type,omitempty"`
	Location       *string `json:"location,omitempty"`
	LocationType   *string `json:"location_type,omitempty"`
	IsCurrentRole  bool    `json:"is_current_role"`
	Achievements   *string `json:"achievements,omitempty"`
}

type EducationHistory struct {
	ID                  int64   `json:"id,omitempty"`
	ProfileID           int64   `json:"-"`
	InstitutionName     string  `json:"institution_name"`
	Degree              string  `json:"degree"`
	FieldOfStudy        *string `json:"field_of_study,omitempty"`
	StartDate           *string `json:"start_date,omitempty"`
	EndDate             *string `json:"end_date,omitempty"`
	Location            *string `json:"location,omitempty"`
	IsCurrentlyStudying bool    `json:"is_currently_studying"`
	Grade               string  `json:"grade"`
	Description         *string `json:"description,omitempty"`
}

type CustomSection struct {
	Title   string `json:"title"`
	Content string `json:"content"`
}

type UserProfile struct {
	ID                   int64
	UserID               int64
	Email                string
	FullName             *string
	PhoneNumber          *string
	LinkedInURL          *string
	ProfessionalURL      *string
	ProfessionalSummary  *string
	Skills               []string
	Location             *string
	CareerStage          *string
	WorkAuthorization    *string
	TargetGraduationYear *int
	DegreeSubject        *string
	WorkExperiences      []WorkExperience
	EducationHistory     []EducationHistory
	CreatedAt            int64
	UpdatedAt            int64
}

type CVVersion struct {
	ID                  int64
	ProfileID           int64
	ShareableLinkID     string
	VersionName         string
	FullName            *string
	Email               *string
	PhoneNumber         *string
	LinkedInURL         *string
	ProfessionalURL     *string
	Location            *string
	ProfessionalSummary *string
	Skills              []string
	WorkExperiences     []WorkExperience
	EducationHistory    []EducationHistory
	CustomSections      []CustomSection
	EditorContent       *string
	SourceType          string
	FileURL             *string
	FilePath            *string
	CreatedAt           int64
	UpdatedAt           int64
}

type CVVersionPatch struct {
	VersionName         *string
	Email               *string
	FullName            *string
	PhoneNumber         *string
	LinkedInURL         *string
	ProfessionalURL     *string
	Location            *string
	ProfessionalSummary *string
	Skills              *[]string
	WorkExperiences     *[]WorkExperience
	EducationHistory    *[]EducationHistory
	CustomSections      *[]CustomSection
	EditorContent       *string
}

type AutofillCVVersionItem struct {
	ID          int64
	VersionName string
	IsDefault   bool
	SourceType  string
	FileURL     *string
	UpdatedAt   *int64
}

type AutofillProfile struct {
	FirstName           string
	LastName            string
	FullName            string
	Email               string
	Phone               *string
	Location            *string
	LinkedInURL         *string
	GitHubURL           *string
	PortfolioURL        *string
	CareerStage         string
	WorkAuthorization   string
	RequiresSponsorship bool
	HasUKRightToWork    bool
	CVVersions          []AutofillCVVersionItem
}

type AutofillPreferencesPatch struct {
	HasGitHubURL          bool
	GitHubURL             *string
	HasPortfolioURL       bool
	PortfolioURL          *string
	HasDefaultCVVersionID bool
	DefaultCVVersionID    *int64
}

type ParsedWorkExperience struct {
	CompanyName    *string `json:"company_name,omitempty"`
	JobTitle       *string `json:"job_title,omitempty"`
	StartDate      *string `json:"start_date,omitempty"`
	EndDate        *string `json:"end_date,omitempty"`
	EmploymentType *string `json:"employment_type,omitempty"`
	Location       *string `json:"location,omitempty"`
	LocationType   *string `json:"location_type,omitempty"`
	IsCurrentRole  *bool   `json:"is_current_role,omitempty"`
	Achievements   *string `json:"achievements,omitempty"`
}

type ParsedEducationHistory struct {
	InstitutionName     *string `json:"institution_name,omitempty"`
	Degree              *string `json:"degree,omitempty"`
	FieldOfStudy        *string `json:"field_of_study,omitempty"`
	StartDate           *string `json:"start_date,omitempty"`
	EndDate             *string `json:"end_date,omitempty"`
	Location            *string `json:"location,omitempty"`
	IsCurrentlyStudying *bool   `json:"is_currently_studying,omitempty"`
	Grade               *string `json:"grade,omitempty"`
	Description         *string `json:"description,omitempty"`
}

type CVParsedResult struct {
	FullName            *string                  `json:"full_name,omitempty"`
	Email               *string                  `json:"email,omitempty"`
	PhoneNumber         *string                  `json:"phone_number,omitempty"`
	LinkedInURL         *string                  `json:"linkedin_url,omitempty"`
	ProfessionalURL     *string                  `json:"professional_url,omitempty"`
	ProfessionalSummary *string                  `json:"professional_summary,omitempty"`
	Skills              []string                 `json:"skills,omitempty"`
	Location            *string                  `json:"location,omitempty"`
	WorkExperiences     []ParsedWorkExperience   `json:"work_experiences,omitempty"`
	EducationHistory    []ParsedEducationHistory `json:"education_history,omitempty"`
}

// IsProfileComplete mirrors legacy _is_master_profile_complete.
func IsProfileComplete(p *UserProfile) bool {
	if p == nil {
		return false
	}
	if p.FullName == nil || strings.TrimSpace(*p.FullName) == "" {
		return false
	}
	if p.ProfessionalSummary == nil || strings.TrimSpace(*p.ProfessionalSummary) == "" {
		return false
	}
	return len(p.WorkExperiences) > 0 || len(p.EducationHistory) > 0
}

// DeriveUKWorkAuthFlags mirrors legacy derive_uk_work_auth_flags in autofill_service.py.
func DeriveUKWorkAuthFlags(workAuth string) (hasUKRightToWork, requiresSponsorship bool) {
	norm := strings.ToLower(strings.TrimSpace(workAuth))
	if norm == "" {
		norm = WorkAuthUKCitizenSettled
	}
	switch norm {
	case WorkAuthSkilledWorkerNeeded:
		return false, true
	case WorkAuthStudentVisa:
		return true, true
	default:
		return true, false
	}
}

func ValidateWorkExperience(w WorkExperience) error {
	if strings.TrimSpace(w.CompanyName) == "" {
		return fmt.Errorf("%w: companyName is required", ErrInvalidInput)
	}
	if strings.TrimSpace(w.JobTitle) == "" {
		return fmt.Errorf("%w: jobTitle is required", ErrInvalidInput)
	}
	if !w.IsCurrentRole && (w.EndDate == nil || strings.TrimSpace(*w.EndDate) == "") {
		return fmt.Errorf("%w: endDate is required when isCurrentRole is false", ErrInvalidInput)
	}
	return nil
}

func ValidateEducationHistory(e EducationHistory) error {
	if strings.TrimSpace(e.InstitutionName) == "" {
		return fmt.Errorf("%w: institutionName is required", ErrInvalidInput)
	}
	if strings.TrimSpace(e.Degree) == "" {
		return fmt.Errorf("%w: degree is required", ErrInvalidInput)
	}
	return nil
}

// ValidateCVStoragePath enforces both traversal hygiene (400) and caller-scoped Firebase Storage
// ownership (403 Forbidden) matching users/{firebase_uid}/cvs/{filename}.
func ValidateCVStoragePath(rawPath, callerFirebaseUID string) error {
	if strings.TrimSpace(callerFirebaseUID) == "" {
		return ErrUnauthorized
	}
	if rawPath == "" || strings.ContainsRune(rawPath, '\x00') || strings.Contains(rawPath, "\\") {
		return fmt.Errorf("%w: invalid storage path", ErrInvalidInput)
	}
	if strings.HasPrefix(rawPath, "/") || strings.Contains(rawPath, "..") {
		return fmt.Errorf("%w: path traversal not allowed", ErrInvalidInput)
	}
	if path.Clean(rawPath) != rawPath {
		return fmt.Errorf("%w: storage path must be normalized", ErrInvalidInput)
	}

	requiredPrefix := "users/" + callerFirebaseUID + "/cvs/"
	if !strings.HasPrefix(rawPath, requiredPrefix) {
		return fmt.Errorf("%w: storage path does not belong to authenticated user", ErrForbidden)
	}
	rest := strings.TrimPrefix(rawPath, requiredPrefix)
	if rest == "" || strings.Contains(rest, "/") {
		return fmt.Errorf("%w: invalid storage filename", ErrInvalidInput)
	}
	return nil
}

// ValidateCVFileURL ensures uploaded CV file URLs are strict https:// Firebase Storage or GCS URLs.

// ValidateOptionalHTTPURL enforces http/https scheme + non-empty host whenever a non-empty URL is supplied
// (matches legacy Pydantic HttpUrl and prevents stored javascript: XSS payloads).
func ValidateOptionalHTTPURL(fieldName string, raw *string) error {
	if raw == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*raw)
	if trimmed == "" {
		return nil
	}
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%w: %s must be a valid http or https URL", ErrInvalidInput, fieldName)
	}
	return nil
}

func ValidateCVFileURL(rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("%w: fileUrl must be a valid https URL", ErrInvalidInput)
	}
	host := strings.ToLower(u.Hostname())
	if host != "firebasestorage.googleapis.com" && host != "storage.googleapis.com" {
		return fmt.Errorf("%w: fileUrl host is not an allowed storage origin", ErrInvalidInput)
	}
	return nil
}

// ValidateCVMimeType enforces the explicit MIME allowlist for POST /api/profile/parse-cv-file.
func ValidateCVMimeType(mimeType string) error {
	norm := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	switch norm {
	case MIMEApplicationPDF,
		MIMEApplicationDOCX,
		MIMEImagePNG,
		MIMEImageJPEG,
		MIMEImageWEBP:
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrUnsupportedMediaType, mimeType)
	}
}

// ExtractDOCXText extracts plain paragraph text from word/document.xml using pure Go stdlib
// with a hard 15 MiB decompressed cap to prevent zip-bomb DoS.
func ExtractDOCXText(raw []byte) (string, error) {
	if len(raw) == 0 {
		return "", fmt.Errorf("%w: empty docx file", ErrInvalidInput)
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return "", fmt.Errorf("%w: invalid docx archive", ErrInvalidInput)
	}

	var docFile *zip.File
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			docFile = f
			break
		}
	}
	if docFile == nil {
		return "", fmt.Errorf("%w: word/document.xml missing in docx", ErrInvalidInput)
	}

	rc, err := docFile.Open()
	if err != nil {
		return "", fmt.Errorf("open word/document.xml: %w", err)
	}
	defer func() { _ = rc.Close() }()

	xmlBytes, err := io.ReadAll(io.LimitReader(rc, MaxDOCXDecompressedBytes+1))
	if err != nil {
		return "", fmt.Errorf("read word/document.xml: %w", err)
	}
	if len(xmlBytes) > MaxDOCXDecompressedBytes {
		return "", fmt.Errorf("%w: docx decompressed content exceeds limit", ErrFileTooLarge)
	}

	dec := xml.NewDecoder(bytes.NewReader(xmlBytes))
	var paragraphs []string
	var cur strings.Builder
	inText := false

	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("%w: malformed docx xml", ErrInvalidInput)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "t":
				inText = true
			case "tab":
				cur.WriteByte('\t')
			case "br":
				cur.WriteByte('\n')
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText = false
			case "p":
				if line := strings.TrimSpace(cur.String()); line != "" {
					paragraphs = append(paragraphs, line)
				}
				cur.Reset()
			}
		case xml.CharData:
			if inText {
				cur.Write(t)
			}
		}
	}
	if line := strings.TrimSpace(cur.String()); line != "" {
		paragraphs = append(paragraphs, line)
	}
	return strings.TrimSpace(strings.Join(paragraphs, "\n")), nil
}
