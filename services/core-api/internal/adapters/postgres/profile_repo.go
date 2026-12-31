package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"discareer.co.uk/core-api/internal/domain"
)

type ProfileRepo struct {
	users *UserRepo
}

func NewProfileRepo(users *UserRepo) *ProfileRepo {
	return &ProfileRepo{users: users}
}

const selectProfileCols = `
	SELECT id, user_id, COALESCE(email, ''), full_name, phone_number,
	       linkedin_url, professional_url, professional_summary,
	       COALESCE(skills, '[]'::jsonb), location,
	       career_stage, work_authorization, target_graduation_year, degree_subject,
	       COALESCE(created_at, 0), COALESCE(updated_at, COALESCE(created_at, 0))
	FROM user_profiles
`

func scanProfile(row pgx.Row) (*domain.UserProfile, error) {
	var p domain.UserProfile
	var skillsRaw []byte
	err := row.Scan(
		&p.ID,
		&p.UserID,
		&p.Email,
		&p.FullName,
		&p.PhoneNumber,
		&p.LinkedInURL,
		&p.ProfessionalURL,
		&p.ProfessionalSummary,
		&skillsRaw,
		&p.Location,
		&p.CareerStage,
		&p.WorkAuthorization,
		&p.TargetGraduationYear,
		&p.DegreeSubject,
		&p.CreatedAt,
		&p.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrProfileNotFound
	}
	if err != nil {
		return nil, err
	}
	p.Skills = decodeStringSliceJSON(skillsRaw)
	p.WorkExperiences = []domain.WorkExperience{}
	p.EducationHistory = []domain.EducationHistory{}
	return &p, nil
}

type rowQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func loadWorkExperiences(ctx context.Context, q rowQuerier, profileID int64) ([]domain.WorkExperience, error) {
	rows, err := q.Query(ctx, `
		SELECT id, profile_id, company_name, job_title, start_date, end_date,
		       employment_type, location, location_type, COALESCE(is_current_role, false), achievements
		FROM work_experiences
		WHERE profile_id = $1
		ORDER BY id ASC
	`, profileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]domain.WorkExperience, 0)
	for rows.Next() {
		var w domain.WorkExperience
		if err := rows.Scan(
			&w.ID, &w.ProfileID, &w.CompanyName, &w.JobTitle, &w.StartDate, &w.EndDate,
			&w.EmploymentType, &w.Location, &w.LocationType, &w.IsCurrentRole, &w.Achievements,
		); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func loadEducationHistory(ctx context.Context, q rowQuerier, profileID int64) ([]domain.EducationHistory, error) {
	rows, err := q.Query(ctx, `
		SELECT id, profile_id, institution_name, degree, field_of_study, start_date, end_date,
		       location, COALESCE(is_currently_studying, false), COALESCE(grade, ''), description
		FROM education_history
		WHERE profile_id = $1
		ORDER BY id ASC
	`, profileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]domain.EducationHistory, 0)
	for rows.Next() {
		var e domain.EducationHistory
		if err := rows.Scan(
			&e.ID, &e.ProfileID, &e.InstitutionName, &e.Degree, &e.FieldOfStudy, &e.StartDate, &e.EndDate,
			&e.Location, &e.IsCurrentlyStudying, &e.Grade, &e.Description,
		); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// GetByUserID loads user_profiles + work_experiences + education_history with 3 indexed queries (zero Cartesian explosion).
func (r *ProfileRepo) GetByUserID(ctx context.Context, userID int64) (*domain.UserProfile, error) {
	p, err := scanProfile(r.users.pool.QueryRow(ctx, selectProfileCols+`WHERE user_id = $1 LIMIT 1`, userID))
	if err != nil {
		return nil, err
	}
	work, err := loadWorkExperiences(ctx, r.users.pool, p.ID)
	if err != nil {
		return nil, err
	}
	edu, err := loadEducationHistory(ctx, r.users.pool, p.ID)
	if err != nil {
		return nil, err
	}
	p.WorkExperiences = work
	p.EducationHistory = edu
	return p, nil
}

func (r *ProfileRepo) Create(ctx context.Context, userID int64, input *domain.UserProfile, actor string, nowUnix int64) (*domain.UserProfile, error) {
	tx, err := r.users.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin create profile tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	safeActor := domain.TruncateAuditActor(actor, domain.MaxAuditActorRunes)
	skills := input.Skills
	if skills == nil {
		skills = []string{}
	}
	skillsJSON, err := json.Marshal(skills)
	if err != nil {
		return nil, fmt.Errorf("marshal skills: %w", err)
	}
	stage := defaultStrPtr(input.CareerStage, domain.CareerStageWorkingProfessional)
	workAuth := defaultStrPtr(input.WorkAuthorization, domain.WorkAuthUKCitizenSettled)

	var profileID int64
	err = tx.QueryRow(ctx, `
		INSERT INTO user_profiles (
			user_id, email, full_name, phone_number, linkedin_url, professional_url,
			professional_summary, skills, location, career_stage, work_authorization,
			target_graduation_year, degree_subject,
			created_at, updated_at, created_by, last_modified_by
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8::jsonb, $9, $10, $11,
			$12, $13,
			$14, $14, $15, $15
		)
		RETURNING id
	`,
		userID, input.Email, input.FullName, input.PhoneNumber, input.LinkedInURL, input.ProfessionalURL,
		input.ProfessionalSummary, string(skillsJSON), input.Location, stage, workAuth,
		input.TargetGraduationYear, input.DegreeSubject,
		nowUnix, safeActor,
	).Scan(&profileID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, domain.ErrProfileAlreadyExists
		}
		return nil, err
	}

	for _, w := range input.WorkExperiences {
		if _, err := insertWorkExperience(ctx, tx, profileID, w, safeActor, nowUnix); err != nil {
			return nil, err
		}
	}
	for _, e := range input.EducationHistory {
		if _, err := insertEducationHistory(ctx, tx, profileID, e, safeActor, nowUnix); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit create profile tx: %w", err)
	}
	return r.GetByUserID(ctx, userID)
}

// Update locks user_profiles FOR UPDATE and diff-upserts child rows strictly scoped by profile_id (zero cross-user IDOR).
func (r *ProfileRepo) Update(ctx context.Context, userID int64, input *domain.UserProfile, actor string, nowUnix int64) (*domain.UserProfile, error) {
	tx, err := r.users.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin update profile tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var profileID int64
	if err := tx.QueryRow(ctx, `SELECT id FROM user_profiles WHERE user_id = $1 FOR UPDATE`, userID).Scan(&profileID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrProfileNotFound
		}
		return nil, err
	}

	safeActor := domain.TruncateAuditActor(actor, domain.MaxAuditActorRunes)
	skills := input.Skills
	if skills == nil {
		skills = []string{}
	}
	skillsJSON, err := json.Marshal(skills)
	if err != nil {
		return nil, fmt.Errorf("marshal skills: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE user_profiles
		SET email = $2,
		    full_name = $3,
		    phone_number = $4,
		    linkedin_url = $5,
		    professional_url = $6,
		    professional_summary = $7,
		    skills = $8::jsonb,
		    location = $9,
		    career_stage = COALESCE($10, career_stage),
		    work_authorization = COALESCE($11, work_authorization),
		    target_graduation_year = $12,
		    degree_subject = $13,
		    updated_at = $14,
		    last_modified_by = $15
		WHERE id = $1
	`,
		profileID, input.Email, input.FullName, input.PhoneNumber, input.LinkedInURL, input.ProfessionalURL,
		input.ProfessionalSummary, string(skillsJSON), input.Location, input.CareerStage, input.WorkAuthorization,
		input.TargetGraduationYear, input.DegreeSubject, nowUnix, safeActor,
	); err != nil {
		return nil, err
	}

	if err := syncWorkExperiences(ctx, tx, profileID, input.WorkExperiences, safeActor, nowUnix); err != nil {
		return nil, err
	}
	if err := syncEducationHistory(ctx, tx, profileID, input.EducationHistory, safeActor, nowUnix); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit update profile tx: %w", err)
	}
	return r.GetByUserID(ctx, userID)
}

func insertWorkExperience(ctx context.Context, tx pgx.Tx, profileID int64, w domain.WorkExperience, actor string, nowUnix int64) (int64, error) {
	empType := defaultStrPtr(w.EmploymentType, "Full-time")
	locType := defaultStrPtr(w.LocationType, "Hybrid")
	var id int64
	err := tx.QueryRow(ctx, `
		INSERT INTO work_experiences (
			profile_id, company_name, job_title, start_date, end_date,
			employment_type, location, location_type, is_current_role, achievements,
			created_at, updated_at, created_by, last_modified_by
		) VALUES (
			$1, $2, $3, $4, $5,
			$6, $7, $8, $9, $10,
			$11, $11, $12, $12
		)
		RETURNING id
	`,
		profileID, w.CompanyName, w.JobTitle, w.StartDate, w.EndDate,
		empType, w.Location, locType, w.IsCurrentRole, w.Achievements,
		nowUnix, actor,
	).Scan(&id)
	return id, err
}

func syncWorkExperiences(ctx context.Context, tx pgx.Tx, profileID int64, items []domain.WorkExperience, actor string, nowUnix int64) error {
	keptIDs := make([]int64, 0, len(items))
	for _, w := range items {
		if w.ID > 0 {
			empType := defaultStrPtr(w.EmploymentType, "Full-time")
			locType := defaultStrPtr(w.LocationType, "Hybrid")
			tag, err := tx.Exec(ctx, `
				UPDATE work_experiences
				SET company_name = $3,
				    job_title = $4,
				    start_date = $5,
				    end_date = $6,
				    employment_type = $7,
				    location = $8,
				    location_type = $9,
				    is_current_role = $10,
				    achievements = $11,
				    updated_at = $12,
				    last_modified_by = $13
				WHERE id = $1 AND profile_id = $2
			`, w.ID, profileID, w.CompanyName, w.JobTitle, w.StartDate, w.EndDate,
				empType, w.Location, locType, w.IsCurrentRole, w.Achievements, nowUnix, actor)
			if err != nil {
				return err
			}
			if tag.RowsAffected() > 0 {
				keptIDs = append(keptIDs, w.ID)
			}
			continue
		}
		newID, err := insertWorkExperience(ctx, tx, profileID, w, actor, nowUnix)
		if err != nil {
			return err
		}
		keptIDs = append(keptIDs, newID)
	}
	return deleteOmittedChildren(ctx, tx, "work_experiences", profileID, keptIDs)
}

func insertEducationHistory(ctx context.Context, tx pgx.Tx, profileID int64, e domain.EducationHistory, actor string, nowUnix int64) (int64, error) {
	var id int64
	err := tx.QueryRow(ctx, `
		INSERT INTO education_history (
			profile_id, institution_name, degree, field_of_study, start_date, end_date,
			location, is_currently_studying, grade, description,
			created_at, updated_at, created_by, last_modified_by
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10,
			$11, $11, $12, $12
		)
		RETURNING id
	`,
		profileID, e.InstitutionName, e.Degree, e.FieldOfStudy, e.StartDate, e.EndDate,
		e.Location, e.IsCurrentlyStudying, e.Grade, e.Description,
		nowUnix, actor,
	).Scan(&id)
	return id, err
}

func syncEducationHistory(ctx context.Context, tx pgx.Tx, profileID int64, items []domain.EducationHistory, actor string, nowUnix int64) error {
	keptIDs := make([]int64, 0, len(items))
	for _, e := range items {
		if e.ID > 0 {
			tag, err := tx.Exec(ctx, `
				UPDATE education_history
				SET institution_name = $3,
				    degree = $4,
				    field_of_study = $5,
				    start_date = $6,
				    end_date = $7,
				    location = $8,
				    is_currently_studying = $9,
				    grade = $10,
				    description = $11,
				    updated_at = $12,
				    last_modified_by = $13
				WHERE id = $1 AND profile_id = $2
			`, e.ID, profileID, e.InstitutionName, e.Degree, e.FieldOfStudy, e.StartDate, e.EndDate,
				e.Location, e.IsCurrentlyStudying, e.Grade, e.Description, nowUnix, actor)
			if err != nil {
				return err
			}
			if tag.RowsAffected() > 0 {
				keptIDs = append(keptIDs, e.ID)
			}
			continue
		}
		newID, err := insertEducationHistory(ctx, tx, profileID, e, actor, nowUnix)
		if err != nil {
			return err
		}
		keptIDs = append(keptIDs, newID)
	}
	return deleteOmittedChildren(ctx, tx, "education_history", profileID, keptIDs)
}

func deleteOmittedChildren(ctx context.Context, tx pgx.Tx, table string, profileID int64, keptIDs []int64) error {
	if len(keptIDs) == 0 {
		_, err := tx.Exec(ctx, fmt.Sprintf(`DELETE FROM %s WHERE profile_id = $1`, table), profileID)
		return err
	}
	placeholders := make([]string, len(keptIDs))
	args := make([]any, 0, len(keptIDs)+1)
	args = append(args, profileID)
	for i, id := range keptIDs {
		placeholders[i] = fmt.Sprintf("$%d", i+2)
		args = append(args, id)
	}
	query := fmt.Sprintf(`DELETE FROM %s WHERE profile_id = $1 AND id NOT IN (%s)`, table, strings.Join(placeholders, ", "))
	_, err := tx.Exec(ctx, query, args...)
	return err
}

func defaultStrPtr(p *string, fallback string) string {
	if p == nil || strings.TrimSpace(*p) == "" {
		return fallback
	}
	return strings.TrimSpace(*p)
}

func (r *ProfileRepo) GetAutofillData(ctx context.Context, firebaseID string) (*domain.User, *domain.UserProfile, []domain.CVVersion, error) {
	user, err := r.users.GetByFirebaseID(ctx, firebaseID)
	if err != nil {
		return nil, nil, nil, err
	}

	profile, err := scanProfile(r.users.pool.QueryRow(ctx, selectProfileCols+`WHERE user_id = $1 LIMIT 1`, user.ID))
	if errors.Is(err, domain.ErrProfileNotFound) {
		return user, nil, []domain.CVVersion{}, nil
	}
	if err != nil {
		return nil, nil, nil, err
	}

	rows, err := r.users.pool.Query(ctx, `
		SELECT id, profile_id, shareable_link_id::text, version_name,
		       source_type::text, file_url, COALESCE(created_at, 0), COALESCE(updated_at, COALESCE(created_at, 0))
		FROM cv_versions
		WHERE profile_id = $1
		ORDER BY COALESCE(updated_at, 0) DESC, id DESC
	`, profile.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()

	cvs := make([]domain.CVVersion, 0)
	for rows.Next() {
		var cv domain.CVVersion
		if err := rows.Scan(
			&cv.ID, &cv.ProfileID, &cv.ShareableLinkID, &cv.VersionName,
			&cv.SourceType, &cv.FileURL, &cv.CreatedAt, &cv.UpdatedAt,
		); err != nil {
			return nil, nil, nil, err
		}
		cvs = append(cvs, cv)
	}
	return user, profile, cvs, rows.Err()
}

// UpdateAutofillMetadata merges only provided autofill keys into users.user_metadata['autofill']
// inside a row-locked transaction without touching completionFlags or other metadata keys.
func (r *ProfileRepo) UpdateAutofillMetadata(ctx context.Context, userID int64, patch domain.AutofillPreferencesPatch, nowUnix int64) error {
	tx, err := r.users.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin autofill metadata tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var rawMeta []byte
	err = tx.QueryRow(ctx, `SELECT COALESCE(user_metadata, '{}'::jsonb) FROM users WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, userID).Scan(&rawMeta)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrUserNotFound
	}
	if err != nil {
		return err
	}

	meta := decodeMapJSON(rawMeta)
	af, ok := meta["autofill"].(map[string]any)
	if !ok || af == nil {
		af = map[string]any{}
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
	meta["autofill"] = af

	updatedRaw, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("marshal user_metadata: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE users
		SET user_metadata = $2::jsonb,
		    updated_at = $3,
		    last_modified_by = 'system'
		WHERE id = $1 AND deleted_at IS NULL
	`, userID, string(updatedRaw), nowUnix); err != nil {
		return err
	}

	return tx.Commit(ctx)
}
