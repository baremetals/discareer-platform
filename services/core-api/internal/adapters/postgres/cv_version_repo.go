package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"discareer.co.uk/core-api/internal/domain"
)

const selectCVCols = `
	SELECT c.id, c.profile_id, c.shareable_link_id::text, c.version_name,
	       c.full_name, c.email, c.phone_number, c.linkedin_url, c.professional_url,
	       c.location, c.professional_summary,
	       COALESCE(c.skills, '[]'::jsonb),
	       COALESCE(c.work_experiences, '[]'::jsonb),
	       COALESCE(c.education_history, '[]'::jsonb),
	       COALESCE(c.custom_sections, '[]'::jsonb),
	       c.editor_content,
	       c.source_type::text,
	       c.file_url, c.file_path,
	       COALESCE(c.created_at, 0), COALESCE(c.updated_at, COALESCE(c.created_at, 0))
	FROM cv_versions c
`

func scanCVVersion(row pgx.Row) (*domain.CVVersion, error) {
	var cv domain.CVVersion
	var skillsRaw, workRaw, eduRaw, customRaw []byte
	err := row.Scan(
		&cv.ID, &cv.ProfileID, &cv.ShareableLinkID, &cv.VersionName,
		&cv.FullName, &cv.Email, &cv.PhoneNumber, &cv.LinkedInURL, &cv.ProfessionalURL,
		&cv.Location, &cv.ProfessionalSummary,
		&skillsRaw, &workRaw, &eduRaw, &customRaw,
		&cv.EditorContent, &cv.SourceType, &cv.FileURL, &cv.FilePath,
		&cv.CreatedAt, &cv.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrCVVersionNotFound
	}
	if err != nil {
		return nil, err
	}
	cv.Skills = decodeStringSliceJSON(skillsRaw)
	if err := json.Unmarshal(workRaw, &cv.WorkExperiences); err != nil || cv.WorkExperiences == nil {
		cv.WorkExperiences = []domain.WorkExperience{}
	}
	if err := json.Unmarshal(eduRaw, &cv.EducationHistory); err != nil || cv.EducationHistory == nil {
		cv.EducationHistory = []domain.EducationHistory{}
	}
	if err := json.Unmarshal(customRaw, &cv.CustomSections); err != nil || cv.CustomSections == nil {
		cv.CustomSections = []domain.CustomSection{}
	}
	return &cv, nil
}

func (r *ProfileRepo) ListByUserID(ctx context.Context, userID int64) (*domain.UserProfile, []domain.CVVersion, error) {
	profile, err := r.GetByUserID(ctx, userID)
	if err != nil {
		return nil, nil, err
	}

	rows, err := r.users.pool.Query(ctx, selectCVCols+`WHERE c.profile_id = $1 ORDER BY c.id ASC`, profile.ID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	out := make([]domain.CVVersion, 0)
	for rows.Next() {
		cv, err := scanCVVersion(rows)
		if err != nil {
			return nil, nil, err
		}
		out = append(out, *cv)
	}
	return profile, out, rows.Err()
}

func (r *ProfileRepo) CountByUserID(ctx context.Context, userID int64) (int, error) {
	var count int
	err := r.users.pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM cv_versions c
		INNER JOIN user_profiles p ON p.id = c.profile_id
		WHERE p.user_id = $1
	`, userID).Scan(&count)
	return count, err
}

// GetOwnedByID enforces CV ownership directly in SQL via INNER JOIN user_profiles (zero IDOR).
func (r *ProfileRepo) GetOwnedByID(ctx context.Context, userID, versionID int64) (*domain.CVVersion, error) {
	row := r.users.pool.QueryRow(ctx, selectCVCols+`
		INNER JOIN user_profiles p ON p.id = c.profile_id
		WHERE c.id = $1 AND p.user_id = $2
		LIMIT 1
	`, versionID, userID)
	return scanCVVersion(row)
}

func (r *ProfileRepo) CreateFromMaster(ctx context.Context, userID int64, versionName, email, shareableLinkID, actor string, nowUnix int64) (*domain.CVVersion, error) {
	profile, err := r.GetByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}

	skillsRaw, err := json.Marshal(profile.Skills)
	if err != nil {
		return nil, err
	}
	workRaw, err := json.Marshal(profile.WorkExperiences)
	if err != nil {
		return nil, err
	}
	eduRaw, err := json.Marshal(profile.EducationHistory)
	if err != nil {
		return nil, err
	}

	safeActor := domain.TruncateAuditActor(actor, domain.MaxAuditActorRunes)

	var newID int64
	err = r.users.pool.QueryRow(ctx, `
		INSERT INTO cv_versions (
			profile_id, shareable_link_id, version_name,
			full_name, email, phone_number, linkedin_url, professional_url,
			location, professional_summary,
			skills, work_experiences, education_history, custom_sections,
			source_type, created_at, updated_at, created_by, last_modified_by
		) VALUES (
			$1, $2::uuid, $3,
			$4, $5, $6, $7, $8,
			$9, $10,
			$11::jsonb, $12::jsonb, $13::jsonb, '[]'::jsonb,
			'PROFILE'::cv_source_type, $14, $14, $15, $15
		)
		RETURNING id
	`,
		profile.ID, shareableLinkID, versionName,
		profile.FullName, email, profile.PhoneNumber, profile.LinkedInURL, profile.ProfessionalURL,
		profile.Location, profile.ProfessionalSummary,
		string(skillsRaw), string(workRaw), string(eduRaw),
		nowUnix, safeActor,
	).Scan(&newID)
	if err != nil {
		return nil, err
	}
	return r.GetOwnedByID(ctx, userID, newID)
}

// CreateFromUpload atomically enforces the one-free-upload rule via SELECT ... FOR UPDATE on user_profiles.
func (r *ProfileRepo) CreateFromUpload(
	ctx context.Context,
	user *domain.User,
	versionName, fileURL, filePath, shareableLinkID, actor string,
	nowUnix int64,
	enforceSingleFreeUpload bool,
) (*domain.CVVersion, error) {
	if enforceSingleFreeUpload {
		if _, err := r.users.EnsureMasterProfile(ctx, user); err != nil {
			return nil, fmt.Errorf("ensure master profile for upload-free: %w", err)
		}
	}

	tx, err := r.users.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin create upload cv tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var profileID int64
	err = tx.QueryRow(ctx, `SELECT id FROM user_profiles WHERE user_id = $1 FOR UPDATE`, user.ID).Scan(&profileID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrProfileNotFound
	}
	if err != nil {
		return nil, err
	}

	if enforceSingleFreeUpload {
		var uploadCount int
		if err := tx.QueryRow(ctx, `
			SELECT COUNT(*) FROM cv_versions WHERE profile_id = $1 AND source_type = 'UPLOAD'::cv_source_type
		`, profileID).Scan(&uploadCount); err != nil {
			return nil, err
		}
		if uploadCount > 0 {
			return nil, domain.ErrFreeUploadUsed
		}
	}

	safeActor := domain.TruncateAuditActor(actor, domain.MaxAuditActorRunes)
	var newID int64
	err = tx.QueryRow(ctx, `
		INSERT INTO cv_versions (
			profile_id, shareable_link_id, version_name,
			skills, work_experiences, education_history, custom_sections,
			source_type, file_url, file_path,
			created_at, updated_at, created_by, last_modified_by
		) VALUES (
			$1, $2::uuid, $3,
			'[]'::jsonb, '[]'::jsonb, '[]'::jsonb, '[]'::jsonb,
			'UPLOAD'::cv_source_type, $4, $5,
			$6, $6, $7, $7
		)
		RETURNING id
	`, profileID, shareableLinkID, versionName, fileURL, filePath, nowUnix, safeActor).Scan(&newID)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit create upload cv tx: %w", err)
	}
	return r.GetOwnedByID(ctx, user.ID, newID)
}

func (r *ProfileRepo) UpdateOwned(ctx context.Context, userID, versionID int64, patch domain.CVVersionPatch, actor string, nowUnix int64) (*domain.CVVersion, error) {
	setClauses := make([]string, 0, 16)
	args := make([]any, 0, 18)
	argIdx := 1

	addField := func(col string, val any) {
		setClauses = append(setClauses, fmt.Sprintf("%s = $%d", col, argIdx))
		args = append(args, val)
		argIdx++
	}
	addJSONField := func(col string, val any) error {
		raw, err := json.Marshal(val)
		if err != nil {
			return err
		}
		setClauses = append(setClauses, fmt.Sprintf("%s = $%d::jsonb", col, argIdx))
		args = append(args, string(raw))
		argIdx++
		return nil
	}

	if patch.VersionName != nil {
		addField("version_name", *patch.VersionName)
	}
	if patch.Email != nil {
		addField("email", *patch.Email)
	}
	if patch.FullName != nil {
		addField("full_name", *patch.FullName)
	}
	if patch.PhoneNumber != nil {
		addField("phone_number", *patch.PhoneNumber)
	}
	if patch.LinkedInURL != nil {
		setClauses = append(setClauses, fmt.Sprintf("linkedin_url = NULLIF($%d, '')", argIdx))
		args = append(args, *patch.LinkedInURL)
		argIdx++
	}
	if patch.ProfessionalURL != nil {
		setClauses = append(setClauses, fmt.Sprintf("professional_url = NULLIF($%d, '')", argIdx))
		args = append(args, *patch.ProfessionalURL)
		argIdx++
	}
	if patch.Location != nil {
		addField("location", *patch.Location)
	}
	if patch.ProfessionalSummary != nil {
		addField("professional_summary", *patch.ProfessionalSummary)
	}
	if patch.Skills != nil {
		if err := addJSONField("skills", *patch.Skills); err != nil {
			return nil, err
		}
	}
	if patch.WorkExperiences != nil {
		if err := addJSONField("work_experiences", *patch.WorkExperiences); err != nil {
			return nil, err
		}
	}
	if patch.EducationHistory != nil {
		if err := addJSONField("education_history", *patch.EducationHistory); err != nil {
			return nil, err
		}
	}
	if patch.CustomSections != nil {
		if err := addJSONField("custom_sections", *patch.CustomSections); err != nil {
			return nil, err
		}
	}
	if patch.EditorContent != nil {
		addField("editor_content", *patch.EditorContent)
	}

	safeActor := domain.TruncateAuditActor(actor, domain.MaxAuditActorRunes)
	addField("updated_at", nowUnix)
	addField("last_modified_by", safeActor)

	idArg := argIdx
	userArg := argIdx + 1
	args = append(args, versionID, userID)

	query := fmt.Sprintf(`
		UPDATE cv_versions c
		SET %s
		FROM user_profiles p
		WHERE c.profile_id = p.id AND c.id = $%d AND p.user_id = $%d
	`, strings.Join(setClauses, ", "), idArg, userArg)

	tag, err := r.users.pool.Exec(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, domain.ErrCVVersionNotFound
	}
	return r.GetOwnedByID(ctx, userID, versionID)
}

func (r *ProfileRepo) DeleteOwned(ctx context.Context, userID, versionID int64) error {
	tag, err := r.users.pool.Exec(ctx, `
		DELETE FROM cv_versions c
		USING user_profiles p
		WHERE c.profile_id = p.id AND c.id = $1 AND p.user_id = $2
	`, versionID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrCVVersionNotFound
	}
	return nil
}
