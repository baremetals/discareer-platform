package memory

import (
	"context"
	"sort"
	"strings"
	"sync"

	"discareer.co.uk/core-api/internal/domain"
)

type ProfileRepo struct {
	mu         sync.Mutex
	users      *UserRepo
	profiles   map[int64]*domain.UserProfile
	cvs        map[int64]*domain.CVVersion
	nextProfID int64
	nextWorkID int64
	nextEduID  int64
	nextCVID   int64
}

func NewProfileRepo(users *UserRepo) *ProfileRepo {
	name := "Daniel Asante"
	summary := "Staff Platform Engineer building cloud-native Go services."
	stage := domain.CareerStageWorkingProfessional
	workAuth := domain.WorkAuthUKCitizenSettled
	start := "Jan 2022"
	loc := "London, UK"
	empType := "Full-time"
	locType := "Hybrid"
	degree := "BSc Computer Science"
	field := "Computer Science"
	eduStart := "Sep 2016"
	eduEnd := "Jun 2019"
	seedTS := int64(1735516800)

	return &ProfileRepo{
		users: users,
		profiles: map[int64]*domain.UserProfile{
			1: {
				ID:                  101,
				UserID:              1,
				Email:               "daniel@discareer.co.uk",
				FullName:            &name,
				ProfessionalSummary: &summary,
				Skills:              []string{"Go", "Kubernetes", "PostgreSQL"},
				Location:            &loc,
				CareerStage:         &stage,
				WorkAuthorization:   &workAuth,
				WorkExperiences: []domain.WorkExperience{
					{
						ID:             1,
						ProfileID:      101,
						CompanyName:    "discareer",
						JobTitle:       "Platform Engineer",
						StartDate:      &start,
						EmploymentType: &empType,
						Location:       &loc,
						LocationType:   &locType,
						IsCurrentRole:  true,
					},
				},
				EducationHistory: []domain.EducationHistory{
					{
						ID:              1,
						ProfileID:       101,
						InstitutionName: "University College London",
						Degree:          degree,
						FieldOfStudy:    &field,
						StartDate:       &eduStart,
						EndDate:         &eduEnd,
						Grade:           "First Class",
					},
				},
				CreatedAt: seedTS,
				UpdatedAt: seedTS,
			},
		},
		cvs: map[int64]*domain.CVVersion{
			501: {
				ID:                  501,
				ProfileID:           101,
				ShareableLinkID:     "11111111-1111-4111-8111-111111111111",
				VersionName:         "Backend Platform CV",
				FullName:            &name,
				Email:               strValPtr("daniel@discareer.co.uk"),
				Location:            &loc,
				ProfessionalSummary: &summary,
				Skills:              []string{"Go", "Kubernetes"},
				WorkExperiences:     []domain.WorkExperience{},
				EducationHistory:    []domain.EducationHistory{},
				CustomSections:      []domain.CustomSection{},
				SourceType:          domain.CVSourceProfile,
				CreatedAt:           seedTS,
				UpdatedAt:           seedTS,
			},
		},
		nextProfID: 102,
		nextWorkID: 2,
		nextEduID:  2,
		nextCVID:   502,
	}
}

func strValPtr(s string) *string { return &s }

func cloneProfile(p *domain.UserProfile) *domain.UserProfile {
	if p == nil {
		return nil
	}
	cp := *p
	cp.Skills = append([]string{}, p.Skills...)
	cp.WorkExperiences = append([]domain.WorkExperience{}, p.WorkExperiences...)
	cp.EducationHistory = append([]domain.EducationHistory{}, p.EducationHistory...)
	return &cp
}

func cloneCV(c *domain.CVVersion) *domain.CVVersion {
	if c == nil {
		return nil
	}
	cp := *c
	cp.Skills = append([]string{}, c.Skills...)
	cp.WorkExperiences = append([]domain.WorkExperience{}, c.WorkExperiences...)
	cp.EducationHistory = append([]domain.EducationHistory{}, c.EducationHistory...)
	cp.CustomSections = append([]domain.CustomSection{}, c.CustomSections...)
	return &cp
}

func (r *ProfileRepo) GetByUserID(_ context.Context, userID int64) (*domain.UserProfile, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.profiles[userID]
	if !ok {
		return nil, domain.ErrProfileNotFound
	}
	return cloneProfile(p), nil
}

func (r *ProfileRepo) Create(_ context.Context, userID int64, input *domain.UserProfile, _ string, nowUnix int64) (*domain.UserProfile, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.profiles[userID]; exists {
		return nil, domain.ErrProfileAlreadyExists
	}
	cp := cloneProfile(input)
	cp.ID = r.nextProfID
	r.nextProfID++
	cp.UserID = userID
	cp.CreatedAt = nowUnix
	cp.UpdatedAt = nowUnix
	for i := range cp.WorkExperiences {
		cp.WorkExperiences[i].ID = r.nextWorkID
		cp.WorkExperiences[i].ProfileID = cp.ID
		r.nextWorkID++
	}
	for i := range cp.EducationHistory {
		cp.EducationHistory[i].ID = r.nextEduID
		cp.EducationHistory[i].ProfileID = cp.ID
		r.nextEduID++
	}
	r.profiles[userID] = cp
	return cloneProfile(cp), nil
}

func (r *ProfileRepo) Update(_ context.Context, userID int64, input *domain.UserProfile, _ string, nowUnix int64) (*domain.UserProfile, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, ok := r.profiles[userID]
	if !ok {
		return nil, domain.ErrProfileNotFound
	}
	cp := cloneProfile(input)
	cp.ID = existing.ID
	cp.UserID = userID
	cp.CreatedAt = existing.CreatedAt
	cp.UpdatedAt = nowUnix
	for i := range cp.WorkExperiences {
		if cp.WorkExperiences[i].ID == 0 {
			cp.WorkExperiences[i].ID = r.nextWorkID
			r.nextWorkID++
		}
		cp.WorkExperiences[i].ProfileID = cp.ID
	}
	for i := range cp.EducationHistory {
		if cp.EducationHistory[i].ID == 0 {
			cp.EducationHistory[i].ID = r.nextEduID
			r.nextEduID++
		}
		cp.EducationHistory[i].ProfileID = cp.ID
	}
	r.profiles[userID] = cp
	return cloneProfile(cp), nil
}

func (r *ProfileRepo) ListByUserID(_ context.Context, userID int64) (*domain.UserProfile, []domain.CVVersion, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.profiles[userID]
	if !ok {
		return nil, nil, domain.ErrProfileNotFound
	}
	out := make([]domain.CVVersion, 0)
	for _, cv := range r.cvs {
		if cv.ProfileID == p.ID {
			out = append(out, *cloneCV(cv))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return cloneProfile(p), out, nil
}

func (r *ProfileRepo) CountByUserID(_ context.Context, userID int64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.profiles[userID]
	if !ok {
		return 0, nil
	}
	n := 0
	for _, cv := range r.cvs {
		if cv.ProfileID == p.ID {
			n++
		}
	}
	return n, nil
}

func (r *ProfileRepo) GetOwnedByID(_ context.Context, userID, versionID int64) (*domain.CVVersion, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.profiles[userID]
	if !ok {
		return nil, domain.ErrCVVersionNotFound
	}
	cv, ok := r.cvs[versionID]
	if !ok || cv.ProfileID != p.ID {
		return nil, domain.ErrCVVersionNotFound
	}
	return cloneCV(cv), nil
}

func (r *ProfileRepo) CreateFromMaster(_ context.Context, userID int64, versionName, email, shareableLinkID, _ string, nowUnix int64) (*domain.CVVersion, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.profiles[userID]
	if !ok {
		return nil, domain.ErrProfileNotFound
	}
	cv := &domain.CVVersion{
		ID:                  r.nextCVID,
		ProfileID:           p.ID,
		ShareableLinkID:     shareableLinkID,
		VersionName:         versionName,
		FullName:            p.FullName,
		Email:               &email,
		PhoneNumber:         p.PhoneNumber,
		LinkedInURL:         p.LinkedInURL,
		ProfessionalURL:     p.ProfessionalURL,
		Location:            p.Location,
		ProfessionalSummary: p.ProfessionalSummary,
		Skills:              append([]string{}, p.Skills...),
		WorkExperiences:     append([]domain.WorkExperience{}, p.WorkExperiences...),
		EducationHistory:    append([]domain.EducationHistory{}, p.EducationHistory...),
		CustomSections:      []domain.CustomSection{},
		SourceType:          domain.CVSourceProfile,
		CreatedAt:           nowUnix,
		UpdatedAt:           nowUnix,
	}
	r.nextCVID++
	r.cvs[cv.ID] = cv
	return cloneCV(cv), nil
}

func (r *ProfileRepo) CreateFromUpload(_ context.Context, user *domain.User, versionName, fileURL, filePath, shareableLinkID, _ string, nowUnix int64, enforceSingleFreeUpload bool) (*domain.CVVersion, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.profiles[user.ID]
	if !ok {
		if !enforceSingleFreeUpload {
			return nil, domain.ErrProfileNotFound
		}
		fn := user.FullName()
		p = &domain.UserProfile{
			ID:        r.nextProfID,
			UserID:    user.ID,
			Email:     user.Email,
			FullName:  &fn,
			Skills:    []string{},
			CreatedAt: nowUnix,
			UpdatedAt: nowUnix,
		}
		r.nextProfID++
		r.profiles[user.ID] = p
	}
	if enforceSingleFreeUpload {
		for _, existing := range r.cvs {
			if existing.ProfileID == p.ID && existing.SourceType == domain.CVSourceUpload {
				return nil, domain.ErrFreeUploadUsed
			}
		}
	}
	cv := &domain.CVVersion{
		ID:               r.nextCVID,
		ProfileID:        p.ID,
		ShareableLinkID:  shareableLinkID,
		VersionName:      versionName,
		Skills:           []string{},
		WorkExperiences:  []domain.WorkExperience{},
		EducationHistory: []domain.EducationHistory{},
		CustomSections:   []domain.CustomSection{},
		SourceType:       domain.CVSourceUpload,
		FileURL:          &fileURL,
		FilePath:         &filePath,
		CreatedAt:        nowUnix,
		UpdatedAt:        nowUnix,
	}
	r.nextCVID++
	r.cvs[cv.ID] = cv
	return cloneCV(cv), nil
}

func (r *ProfileRepo) UpdateOwned(_ context.Context, userID, versionID int64, patch domain.CVVersionPatch, _ string, nowUnix int64) (*domain.CVVersion, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.profiles[userID]
	if !ok {
		return nil, domain.ErrCVVersionNotFound
	}
	cv, ok := r.cvs[versionID]
	if !ok || cv.ProfileID != p.ID {
		return nil, domain.ErrCVVersionNotFound
	}
	if patch.VersionName != nil {
		cv.VersionName = *patch.VersionName
	}
	if patch.Email != nil {
		cv.Email = patch.Email
	}
	if patch.FullName != nil {
		cv.FullName = patch.FullName
	}
	if patch.PhoneNumber != nil {
		cv.PhoneNumber = patch.PhoneNumber
	}
	if patch.LinkedInURL != nil {
		if strings.TrimSpace(*patch.LinkedInURL) == "" {
			cv.LinkedInURL = nil
		} else {
			v := strings.TrimSpace(*patch.LinkedInURL)
			cv.LinkedInURL = &v
		}
	}
	if patch.ProfessionalURL != nil {
		if strings.TrimSpace(*patch.ProfessionalURL) == "" {
			cv.ProfessionalURL = nil
		} else {
			v := strings.TrimSpace(*patch.ProfessionalURL)
			cv.ProfessionalURL = &v
		}
	}
	if patch.Location != nil {
		cv.Location = patch.Location
	}
	if patch.ProfessionalSummary != nil {
		cv.ProfessionalSummary = patch.ProfessionalSummary
	}
	if patch.Skills != nil {
		cv.Skills = append([]string{}, (*patch.Skills)...)
	}
	if patch.WorkExperiences != nil {
		cv.WorkExperiences = append([]domain.WorkExperience{}, (*patch.WorkExperiences)...)
	}
	if patch.EducationHistory != nil {
		cv.EducationHistory = append([]domain.EducationHistory{}, (*patch.EducationHistory)...)
	}
	if patch.CustomSections != nil {
		cv.CustomSections = append([]domain.CustomSection{}, (*patch.CustomSections)...)
	}
	if patch.EditorContent != nil {
		cv.EditorContent = patch.EditorContent
	}
	cv.UpdatedAt = nowUnix
	return cloneCV(cv), nil
}

func (r *ProfileRepo) DeleteOwned(_ context.Context, userID, versionID int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.profiles[userID]
	if !ok {
		return domain.ErrCVVersionNotFound
	}
	cv, ok := r.cvs[versionID]
	if !ok || cv.ProfileID != p.ID {
		return domain.ErrCVVersionNotFound
	}
	delete(r.cvs, versionID)
	return nil
}

func (r *ProfileRepo) GetAutofillData(ctx context.Context, firebaseID string) (*domain.User, *domain.UserProfile, []domain.CVVersion, error) {
	u, err := r.users.GetByFirebaseID(ctx, firebaseID)
	if err != nil {
		return nil, nil, nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	p := cloneProfile(r.profiles[u.ID])
	cvs := make([]domain.CVVersion, 0)
	if p != nil {
		for _, cv := range r.cvs {
			if cv.ProfileID == p.ID {
				cvs = append(cvs, *cloneCV(cv))
			}
		}
		sort.Slice(cvs, func(i, j int) bool {
			if cvs[i].UpdatedAt != cvs[j].UpdatedAt {
				return cvs[i].UpdatedAt > cvs[j].UpdatedAt
			}
			return cvs[i].ID > cvs[j].ID
		})
	}
	return u, p, cvs, nil
}

func (r *ProfileRepo) UpdateAutofillMetadata(_ context.Context, userID int64, patch domain.AutofillPreferencesPatch, nowUnix int64) error {
	r.users.mu.Lock()
	defer r.users.mu.Unlock()
	for i := range r.users.users {
		if r.users.users[i].ID == userID && r.users.users[i].DeletedAt == nil {
			if r.users.users[i].UserMetadata == nil {
				r.users.users[i].UserMetadata = map[string]any{}
			}
			af, ok := r.users.users[i].UserMetadata["autofill"].(map[string]any)
			if !ok {
				af = map[string]any{}
				r.users.users[i].UserMetadata["autofill"] = af
			}
			if patch.HasGitHubURL {
				if patch.GitHubURL == nil || strings.TrimSpace(*patch.GitHubURL) == "" {
					af["github_url"] = nil
				} else {
					af["github_url"] = strings.TrimSpace(*patch.GitHubURL)
				}
			}
			if patch.HasPortfolioURL {
				if patch.PortfolioURL == nil || strings.TrimSpace(*patch.PortfolioURL) == "" {
					af["portfolio_url"] = nil
				} else {
					af["portfolio_url"] = strings.TrimSpace(*patch.PortfolioURL)
				}
			}
			if patch.HasDefaultCVVersionID {
				if patch.DefaultCVVersionID == nil {
					af["default_cv_version_id"] = nil
				} else {
					af["default_cv_version_id"] = *patch.DefaultCVVersionID
				}
			}
			r.users.users[i].UpdatedAt = nowUnix
			return nil
		}
	}
	return domain.ErrUserNotFound
}

type FakeFileStorage struct {
	mu    sync.Mutex
	Files map[string][]byte
	Err   error
}

func (f *FakeFileStorage) Download(_ context.Context, objectPath string, maxBytes int64) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return nil, f.Err
	}
	b, ok := f.Files[objectPath]
	if !ok {
		return nil, domain.ErrFileNotFound
	}
	if int64(len(b)) > maxBytes {
		return nil, domain.ErrFileTooLarge
	}
	return append([]byte(nil), b...), nil
}

type FakeCVAI struct {
	mu           sync.Mutex
	ParsedResult *domain.CVParsedResult
	RewriteOut   string
	Err          error
	LastTextIn   string
	LastFileMIME string
}

func (f *FakeCVAI) ParseCVText(_ context.Context, _ int64, cvText string) (*domain.CVParsedResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.LastTextIn = cvText
	if f.Err != nil {
		return nil, f.Err
	}
	if f.ParsedResult == nil {
		return &domain.CVParsedResult{}, nil
	}
	cp := *f.ParsedResult
	return &cp, nil
}

func (f *FakeCVAI) ParseCVFile(_ context.Context, _ int64, _ []byte, mimeType string) (*domain.CVParsedResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.LastFileMIME = mimeType
	if f.Err != nil {
		return nil, f.Err
	}
	if f.ParsedResult == nil {
		return &domain.CVParsedResult{}, nil
	}
	cp := *f.ParsedResult
	return &cp, nil
}

func (f *FakeCVAI) RewriteCVSection(_ context.Context, _ int64, _, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return "", f.Err
	}
	return f.RewriteOut, nil
}
