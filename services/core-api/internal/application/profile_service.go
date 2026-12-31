package application

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"discareer.co.uk/core-api/internal/domain"
	"discareer.co.uk/core-api/internal/ports"
)

type ProfileService struct {
	users        ports.UserRepository
	profiles     ports.ProfileRepository
	cvs          ports.CVVersionRepository
	storage      ports.FileStorage
	ai           ports.CVAIProcessor
	entitlements ports.EntitlementChecker
	nowFunc      func() time.Time
}

func NewProfileService(
	users ports.UserRepository,
	profiles ports.ProfileRepository,
	cvs ports.CVVersionRepository,
	storage ports.FileStorage,
	ai ports.CVAIProcessor,
	entitlements ports.EntitlementChecker,
) *ProfileService {
	return &ProfileService{
		users:        users,
		profiles:     profiles,
		cvs:          cvs,
		storage:      storage,
		ai:           ai,
		entitlements: entitlements,
		nowFunc:      func() time.Time { return time.Now().UTC() },
	}
}

func newUUIDv4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func (s *ProfileService) GetMasterProfile(ctx context.Context, firebaseUID string) (*domain.UserProfile, error) {
	if strings.TrimSpace(firebaseUID) == "" {
		return nil, domain.ErrUnauthorized
	}
	user, err := s.users.GetByFirebaseID(ctx, firebaseUID)
	if err != nil {
		return nil, err
	}

	profile, err := s.profiles.GetByUserID(ctx, user.ID)
	if errors.Is(err, domain.ErrProfileNotFound) {
		if _, ensureErr := s.users.EnsureMasterProfile(ctx, user); ensureErr != nil {
			return nil, fmt.Errorf("ensure master profile: %w", ensureErr)
		}
		profile, err = s.profiles.GetByUserID(ctx, user.ID)
	}
	if err != nil {
		return nil, err
	}
	return profile, nil
}

func (s *ProfileService) CreateMasterProfile(ctx context.Context, firebaseUID string, input *domain.UserProfile) (*domain.UserProfile, error) {
	if strings.TrimSpace(firebaseUID) == "" {
		return nil, domain.ErrUnauthorized
	}
	if err := validateProfileInput(input); err != nil {
		return nil, err
	}
	user, err := s.users.GetByFirebaseID(ctx, firebaseUID)
	if err != nil {
		return nil, err
	}

	actor := domain.TruncateAuditActor(user.FullName(), domain.MaxAuditActorRunes)
	return s.profiles.Create(ctx, user.ID, input, actor, s.nowFunc().Unix())
}

func (s *ProfileService) UpdateMasterProfile(ctx context.Context, firebaseUID string, input *domain.UserProfile) (*domain.UserProfile, error) {
	if strings.TrimSpace(firebaseUID) == "" {
		return nil, domain.ErrUnauthorized
	}
	if err := validateProfileInput(input); err != nil {
		return nil, err
	}
	user, err := s.users.GetByFirebaseID(ctx, firebaseUID)
	if err != nil {
		return nil, err
	}

	actor := domain.TruncateAuditActor(user.FullName(), domain.MaxAuditActorRunes)
	return s.profiles.Update(ctx, user.ID, input, actor, s.nowFunc().Unix())
}

func validateProfileInput(p *domain.UserProfile) error {
	if p == nil {
		return fmt.Errorf("%w: profile payload is required", domain.ErrInvalidInput)
	}
	p.Email = strings.ToLower(strings.TrimSpace(p.Email))
	if p.Email == "" || !strings.Contains(p.Email, "@") {
		return fmt.Errorf("%w: valid email is required", domain.ErrInvalidInput)
	}
	if err := domain.ValidateOptionalHTTPURL("linkedinUrl", p.LinkedInURL); err != nil {
		return err
	}
	if err := domain.ValidateOptionalHTTPURL("professionalUrl", p.ProfessionalURL); err != nil {
		return err
	}
	for _, w := range p.WorkExperiences {
		if err := domain.ValidateWorkExperience(w); err != nil {
			return err
		}
	}
	for _, e := range p.EducationHistory {
		if err := domain.ValidateEducationHistory(e); err != nil {
			return err
		}
	}
	return nil
}

func (s *ProfileService) ListCVVersions(ctx context.Context, firebaseUID string) ([]domain.CVVersion, bool, error) {
	if strings.TrimSpace(firebaseUID) == "" {
		return nil, false, domain.ErrUnauthorized
	}
	user, err := s.users.GetByFirebaseID(ctx, firebaseUID)
	if err != nil {
		return nil, false, err
	}
	profile, versions, err := s.cvs.ListByUserID(ctx, user.ID)
	if err != nil {
		return nil, false, err
	}
	return versions, domain.IsProfileComplete(profile), nil
}

func (s *ProfileService) CreateCVVersion(ctx context.Context, firebaseUID, versionName, email string) (*domain.CVVersion, error) {
	if strings.TrimSpace(firebaseUID) == "" {
		return nil, domain.ErrUnauthorized
	}
	versionName = strings.TrimSpace(versionName)
	email = strings.ToLower(strings.TrimSpace(email))
	if versionName == "" || len(versionName) > 255 || email == "" || !strings.Contains(email, "@") {
		return nil, fmt.Errorf("%w: versionName and valid email are required", domain.ErrInvalidInput)
	}
	user, err := s.users.GetByFirebaseID(ctx, firebaseUID)
	if err != nil {
		return nil, err
	}
	if s.entitlements != nil {
		if err := s.entitlements.Check(ctx, user, domain.FeatureCVVersions); err != nil {
			return nil, err
		}
	}

	actor := domain.TruncateAuditActor(user.FullName(), domain.MaxAuditActorRunes)
	return s.cvs.CreateFromMaster(ctx, user.ID, versionName, email, newUUIDv4(), actor, s.nowFunc().Unix())
}

func (s *ProfileService) GetCVVersion(ctx context.Context, firebaseUID string, versionID int64) (*domain.CVVersion, error) {
	if strings.TrimSpace(firebaseUID) == "" {
		return nil, domain.ErrUnauthorized
	}
	if versionID <= 0 {
		return nil, fmt.Errorf("%w: invalid versionId", domain.ErrInvalidInput)
	}
	user, err := s.users.GetByFirebaseID(ctx, firebaseUID)
	if err != nil {
		return nil, err
	}
	return s.cvs.GetOwnedByID(ctx, user.ID, versionID)
}

func (s *ProfileService) UpdateCVVersion(ctx context.Context, firebaseUID string, versionID int64, patch domain.CVVersionPatch) (*domain.CVVersion, error) {
	if strings.TrimSpace(firebaseUID) == "" {
		return nil, domain.ErrUnauthorized
	}
	if versionID <= 0 {
		return nil, fmt.Errorf("%w: invalid versionId", domain.ErrInvalidInput)
	}
	if patch.Email != nil {
		norm := strings.ToLower(strings.TrimSpace(*patch.Email))
		if norm != "" && !strings.Contains(norm, "@") {
			return nil, fmt.Errorf("%w: invalid email", domain.ErrInvalidInput)
		}
		patch.Email = &norm
	}
	if patch.LinkedInURL != nil {
		trimmed := strings.TrimSpace(*patch.LinkedInURL)
		patch.LinkedInURL = &trimmed
		if err := domain.ValidateOptionalHTTPURL("linkedinUrl", patch.LinkedInURL); err != nil {
			return nil, err
		}
	}
	if patch.ProfessionalURL != nil {
		trimmed := strings.TrimSpace(*patch.ProfessionalURL)
		patch.ProfessionalURL = &trimmed
		if err := domain.ValidateOptionalHTTPURL("professionalUrl", patch.ProfessionalURL); err != nil {
			return nil, err
		}
	}
	if patch.WorkExperiences != nil {
		for _, w := range *patch.WorkExperiences {
			if err := domain.ValidateWorkExperience(w); err != nil {
				return nil, err
			}
		}
	}
	if patch.EducationHistory != nil {
		for _, e := range *patch.EducationHistory {
			if err := domain.ValidateEducationHistory(e); err != nil {
				return nil, err
			}
		}
	}

	user, err := s.users.GetByFirebaseID(ctx, firebaseUID)
	if err != nil {
		return nil, err
	}
	actor := domain.TruncateAuditActor(user.FullName(), domain.MaxAuditActorRunes)
	return s.cvs.UpdateOwned(ctx, user.ID, versionID, patch, actor, s.nowFunc().Unix())
}

func (s *ProfileService) DeleteCVVersion(ctx context.Context, firebaseUID string, versionID int64) error {
	if strings.TrimSpace(firebaseUID) == "" {
		return domain.ErrUnauthorized
	}
	if versionID <= 0 {
		return fmt.Errorf("%w: invalid versionId", domain.ErrInvalidInput)
	}
	user, err := s.users.GetByFirebaseID(ctx, firebaseUID)
	if err != nil {
		return err
	}
	return s.cvs.DeleteOwned(ctx, user.ID, versionID)
}

func (s *ProfileService) CreateCVVersionFromUpload(ctx context.Context, firebaseUID, versionName, fileURL, filePath string) (*domain.CVVersion, error) {
	return s.createUploadedCV(ctx, firebaseUID, versionName, fileURL, filePath, false)
}

func (s *ProfileService) CreateCVVersionFromFreeUpload(ctx context.Context, firebaseUID, versionName, fileURL, filePath string) (*domain.CVVersion, error) {
	return s.createUploadedCV(ctx, firebaseUID, versionName, fileURL, filePath, true)
}

func (s *ProfileService) createUploadedCV(
	ctx context.Context,
	firebaseUID, versionName, fileURL, filePath string,
	freeUpload bool,
) (*domain.CVVersion, error) {
	if strings.TrimSpace(firebaseUID) == "" {
		return nil, domain.ErrUnauthorized
	}
	versionName = strings.TrimSpace(versionName)
	if versionName == "" || len(versionName) > 255 {
		return nil, fmt.Errorf("%w: versionName is required", domain.ErrInvalidInput)
	}
	if err := domain.ValidateCVStoragePath(filePath, firebaseUID); err != nil {
		return nil, err
	}
	if err := domain.ValidateCVFileURL(fileURL); err != nil {
		return nil, err
	}

	user, err := s.users.GetByFirebaseID(ctx, firebaseUID)
	if err != nil {
		return nil, err
	}

	if s.entitlements != nil {
		if !freeUpload {
			if err := s.entitlements.Check(ctx, user, domain.FeatureCVFileUpload); err != nil {
				return nil, err
			}
		}
		if err := s.entitlements.Check(ctx, user, domain.FeatureCVVersions); err != nil {
			return nil, err
		}
	}

	actor := domain.TruncateAuditActor(user.FullName(), domain.MaxAuditActorRunes)
	return s.cvs.CreateFromUpload(ctx, user, versionName, strings.TrimSpace(fileURL), filePath, newUUIDv4(), actor, s.nowFunc().Unix(), freeUpload)
}

func (s *ProfileService) ParseCVText(ctx context.Context, firebaseUID, cvText string) (*domain.CVParsedResult, error) {
	if strings.TrimSpace(firebaseUID) == "" {
		return nil, domain.ErrUnauthorized
	}
	n := utf8.RuneCountInString(cvText)
	if n < domain.MinCVTextRunes || n > domain.MaxCVTextRunes {
		return nil, fmt.Errorf("%w: cvText must be between %d and %d characters", domain.ErrInvalidInput, domain.MinCVTextRunes, domain.MaxCVTextRunes)
	}
	if s.ai == nil {
		return nil, domain.ErrAIUnavailable
	}
	user, err := s.users.GetByFirebaseID(ctx, firebaseUID)
	if err != nil {
		return nil, err
	}

	parsed, err := s.ai.ParseCVText(ctx, user.ID, cvText)
	if err != nil {
		return nil, err
	}
	applyNameFallback(parsed, cvText)
	return parsed, nil
}

func (s *ProfileService) ParseCVFile(ctx context.Context, firebaseUID, objectPath, contentType string) (*domain.CVParsedResult, error) {
	if strings.TrimSpace(firebaseUID) == "" {
		return nil, domain.ErrUnauthorized
	}
	if err := domain.ValidateCVStoragePath(objectPath, firebaseUID); err != nil {
		return nil, err
	}
	if err := domain.ValidateCVMimeType(contentType); err != nil {
		return nil, err
	}
	if s.storage == nil || s.ai == nil {
		return nil, domain.ErrAIUnavailable
	}
	user, err := s.users.GetByFirebaseID(ctx, firebaseUID)
	if err != nil {
		return nil, err
	}

	rawBytes, err := s.storage.Download(ctx, objectPath, domain.MaxCVFileBytes)
	if err != nil {
		return nil, err
	}

	normMime := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	isDOCX := normMime == domain.MIMEApplicationDOCX || strings.HasSuffix(strings.ToLower(objectPath), ".docx")
	if isDOCX {
		extracted, err := domain.ExtractDOCXText(rawBytes)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(extracted) == "" {
			return nil, fmt.Errorf("%w: failed to extract text from Word document; please try a PDF version", domain.ErrInvalidInput)
		}
		parsed, err := s.ai.ParseCVText(ctx, user.ID, extracted)
		if err != nil {
			return nil, err
		}
		applyNameFallback(parsed, extracted)
		return parsed, nil
	}

	return s.ai.ParseCVFile(ctx, user.ID, rawBytes, normMime)
}

func (s *ProfileService) RewriteCVSection(ctx context.Context, firebaseUID, fullCVContext, targetText string) (string, error) {
	if strings.TrimSpace(firebaseUID) == "" {
		return "", domain.ErrUnauthorized
	}
	if strings.TrimSpace(fullCVContext) == "" || strings.TrimSpace(targetText) == "" {
		return "", fmt.Errorf("%w: fullCvContext and targetText are required", domain.ErrInvalidInput)
	}
	if s.ai == nil {
		return "", domain.ErrAIUnavailable
	}
	user, err := s.users.GetByFirebaseID(ctx, firebaseUID)
	if err != nil {
		return "", err
	}
	if s.entitlements != nil {
		if err := s.entitlements.Check(ctx, user, domain.FeatureCVAIRewrite); err != nil {
			return "", err
		}
	}
	return s.ai.RewriteCVSection(ctx, user.ID, fullCVContext, targetText)
}

func (s *ProfileService) GetAutofillProfile(ctx context.Context, firebaseUID string) (*domain.AutofillProfile, error) {
	if strings.TrimSpace(firebaseUID) == "" {
		return nil, domain.ErrUnauthorized
	}
	user, profile, cvs, err := s.profiles.GetAutofillData(ctx, firebaseUID)
	if err != nil {
		return nil, err
	}
	return buildAutofillProfile(user, profile, cvs), nil
}

func (s *ProfileService) UpdateAutofillPreferences(ctx context.Context, firebaseUID string, patch domain.AutofillPreferencesPatch) (*domain.AutofillProfile, error) {
	if strings.TrimSpace(firebaseUID) == "" {
		return nil, domain.ErrUnauthorized
	}
	if patch.GitHubURL != nil && len(strings.TrimSpace(*patch.GitHubURL)) > 255 {
		return nil, fmt.Errorf("%w: githubUrl must be <= 255 characters", domain.ErrInvalidInput)
	}
	if patch.PortfolioURL != nil && len(strings.TrimSpace(*patch.PortfolioURL)) > 255 {
		return nil, fmt.Errorf("%w: portfolioUrl must be <= 255 characters", domain.ErrInvalidInput)
	}

	user, err := s.users.GetByFirebaseID(ctx, firebaseUID)
	if err != nil {
		return nil, err
	}
	if err := s.profiles.UpdateAutofillMetadata(ctx, user.ID, patch, s.nowFunc().Unix()); err != nil {
		return nil, err
	}
	return s.GetAutofillProfile(ctx, firebaseUID)
}

func buildAutofillProfile(user *domain.User, profile *domain.UserProfile, cvs []domain.CVVersion) *domain.AutofillProfile {
	autofillMeta := map[string]any{}
	if user.UserMetadata != nil {
		if m, ok := user.UserMetadata["autofill"].(map[string]any); ok {
			autofillMeta = m
		}
	}

	firstName := strings.TrimSpace(user.FirstName)
	lastName := strings.TrimSpace(user.LastName)
	profileFullName := ""
	if profile != nil && profile.FullName != nil {
		profileFullName = strings.TrimSpace(*profile.FullName)
	}
	fullName := profileFullName
	if fullName == "" {
		fullName = strings.TrimSpace(firstName + " " + lastName)
	}
	if firstName == "" && fullName != "" {
		parts := strings.Fields(fullName)
		if len(parts) > 0 {
			firstName = parts[0]
			if lastName == "" && len(parts) > 1 {
				lastName = strings.Join(parts[1:], " ")
			}
		}
	}

	email := strings.ToLower(strings.TrimSpace(user.Email))
	if profile != nil && strings.TrimSpace(profile.Email) != "" {
		email = strings.ToLower(strings.TrimSpace(profile.Email))
	}

	var professionalURL *string
	if profile != nil {
		professionalURL = optTrimPtr(profile.ProfessionalURL)
	}
	githubURL := optTrimAny(autofillMeta["github_url"])
	if githubURL == nil && professionalURL != nil && strings.Contains(strings.ToLower(*professionalURL), "github.com") {
		v := *professionalURL
		githubURL = &v
	}
	portfolioURL := optTrimAny(autofillMeta["portfolio_url"])
	if portfolioURL == nil && professionalURL != nil && (githubURL == nil || *professionalURL != *githubURL) {
		v := *professionalURL
		portfolioURL = &v
	}

	careerStage := domain.CareerStageWorkingProfessional
	workAuth := domain.WorkAuthUKCitizenSettled
	var phone, location, linkedinURL *string
	if profile != nil {
		if s := optTrimPtr(profile.CareerStage); s != nil {
			careerStage = *s
		}
		if s := optTrimPtr(profile.WorkAuthorization); s != nil {
			workAuth = *s
		}
		phone = optTrimPtr(profile.PhoneNumber)
		location = optTrimPtr(profile.Location)
		linkedinURL = optTrimPtr(profile.LinkedInURL)
	}
	hasRTW, requiresSponsor := domain.DeriveUKWorkAuthFlags(workAuth)

	var preferredID int64
	switch v := autofillMeta["default_cv_version_id"].(type) {
	case float64:
		preferredID = int64(v)
	case int64:
		preferredID = v
	case int:
		preferredID = int64(v)
	}

	var defaultID int64
	if preferredID > 0 {
		for _, cv := range cvs {
			if cv.ID == preferredID {
				defaultID = preferredID
				break
			}
		}
	}
	if defaultID == 0 {
		for _, cv := range cvs {
			if cv.FileURL != nil && strings.TrimSpace(*cv.FileURL) != "" {
				defaultID = cv.ID
				break
			}
		}
	}
	if defaultID == 0 && len(cvs) > 0 {
		defaultID = cvs[0].ID
	}

	items := make([]domain.AutofillCVVersionItem, 0, len(cvs))
	for _, cv := range cvs {
		name := strings.TrimSpace(cv.VersionName)
		if name == "" {
			name = "My CV"
		}
		src := strings.TrimSpace(cv.SourceType)
		if src == "" {
			src = domain.CVSourceProfile
		}
		var updatedPtr *int64
		if cv.UpdatedAt > 0 {
			ts := cv.UpdatedAt
			updatedPtr = &ts
		}
		items = append(items, domain.AutofillCVVersionItem{
			ID:          cv.ID,
			VersionName: name,
			IsDefault:   defaultID > 0 && cv.ID == defaultID,
			SourceType:  src,
			FileURL:     optTrimPtr(cv.FileURL),
			UpdatedAt:   updatedPtr,
		})
	}

	return &domain.AutofillProfile{
		FirstName:           firstName,
		LastName:            lastName,
		FullName:            fullName,
		Email:               email,
		Phone:               phone,
		Location:            location,
		LinkedInURL:         linkedinURL,
		GitHubURL:           githubURL,
		PortfolioURL:        portfolioURL,
		CareerStage:         careerStage,
		WorkAuthorization:   workAuth,
		RequiresSponsorship: requiresSponsor,
		HasUKRightToWork:    hasRTW,
		CVVersions:          items,
	}
}

func optTrimPtr(s *string) *string {
	if s == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*s)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

func optTrimAny(v any) *string {
	s, ok := v.(string)
	if !ok {
		return nil
	}
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

func applyNameFallback(parsed *domain.CVParsedResult, fallbackText string) {
	if parsed == nil || (parsed.FullName != nil && strings.TrimSpace(*parsed.FullName) != "") || fallbackText == "" {
		return
	}
	lines := strings.Split(strings.TrimSpace(fallbackText), "\n")
	for i := 0; i < len(lines) && i < 5; i++ {
		line := strings.TrimSpace(lines[i])
		words := strings.Fields(line)
		if len(words) > 1 && len(words) < 5 {
			parsed.FullName = &line
			return
		}
	}
}
