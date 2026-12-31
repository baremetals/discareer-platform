package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"discareer.co.uk/core-api/internal/domain"
)

type UserRepo struct {
	pool *pgxpool.Pool
}

func NewUserRepo(ctx context.Context, rawURL string) (*UserRepo, error) {
	connStr := normalizePostgresURL(rawURL)
	cfg, err := pgxpool.ParseConfig(connStr)
	if err != nil {
		return nil, fmt.Errorf("parse pgx pool config: %w", err)
	}
	// Disable named prepared-statement caching for PgBouncer / Supabase / Neon transaction poolers (INC-010).
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pgx pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	return &UserRepo{pool: pool}, nil
}

func (r *UserRepo) Close() {
	r.pool.Close()
}

func (r *UserRepo) Ping(ctx context.Context) error {
	return r.pool.Ping(ctx)
}

func normalizePostgresURL(raw string) string {
	s := strings.TrimSpace(raw)
	for _, driver := range []string{"+asyncpg", "+psycopg2", "+psycopg"} {
		s = strings.Replace(s, "postgresql"+driver+"://", "postgresql://", 1)
	}
	return s
}

const selectUserCols = `
	SELECT u.id,
	       COALESCE(u.firebase_id, ''),
	       u.email,
	       COALESCE(u.first_name, ''),
	       COALESCE(u.last_name, ''),
	       u.user_ai_name,
	       u.avatar,
	       u.bio,
	       COALESCE(u.status, 'active'),
	       COALESCE(u.role, 'user'),
	       COALESCE(u.provider, 'system_email_firebase'),
	       COALESCE(u.provider_id, ''),
	       COALESCE(u.accepted_terms, false),
	       COALESCE(u.has_taken_questionnaire, false),
	       COALESCE(u.has_user_onboarded, false),
	       COALESCE(u.selected_career_paths, '[]'::jsonb),
	       COALESCE(u.selected_interests, '[]'::jsonb),
	       COALESCE(u.user_metadata, '{}'::jsonb),
	       COALESCE(u.stripe_customer_id, ''),
	       COALESCE(u.subscription_status, 'free'),
	       COALESCE(u.created_at, 0),
	       COALESCE(u.updated_at, COALESCE(u.created_at, 0)),
	       u.deleted_at,
	       COALESCE(u.deleted_by, '')
	FROM users u
`

func scanUser(row pgx.Row) (*domain.User, error) {
	var u domain.User
	var rawSubStatus string
	var careerPathsRaw, interestsRaw, metaRaw []byte
	var deletedAt *time.Time

	err := row.Scan(
		&u.ID,
		&u.FirebaseID,
		&u.Email,
		&u.FirstName,
		&u.LastName,
		&u.UserAIName,
		&u.Avatar,
		&u.Bio,
		&u.Status,
		&u.Role,
		&u.Provider,
		&u.ProviderID,
		&u.AcceptedTerms,
		&u.HasTakenQuestionnaire,
		&u.HasUserOnboarded,
		&careerPathsRaw,
		&interestsRaw,
		&metaRaw,
		&u.StripeCustomerID,
		&rawSubStatus,
		&u.CreatedAt,
		&u.UpdatedAt,
		&deletedAt,
		&u.DeletedBy,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	u.SubscriptionStatus = strings.ToLower(strings.TrimSpace(rawSubStatus))
	u.DeletedAt = deletedAt
	u.SelectedCareerPaths = decodeStringSliceJSON(careerPathsRaw)
	u.SelectedInterests = decodeStringSliceJSON(interestsRaw)
	u.UserMetadata = decodeMapJSON(metaRaw)
	return &u, nil
}

func decodeStringSliceJSON(raw []byte) []string {
	if len(raw) == 0 {
		return []string{}
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return []string{}
	}
	return out
}

func decodeMapJSON(raw []byte) map[string]any {
	if len(raw) == 0 {
		return map[string]any{}
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return map[string]any{}
	}
	return out
}

func (r *UserRepo) GetByID(ctx context.Context, id int64) (*domain.User, error) {
	row := r.pool.QueryRow(ctx, selectUserCols+`WHERE u.id = $1 AND u.deleted_at IS NULL LIMIT 1`, id)
	return scanUser(row)
}

func (r *UserRepo) GetByEmail(ctx context.Context, email string) (*domain.User, error) {
	norm := strings.ToLower(strings.TrimSpace(email))
	row := r.pool.QueryRow(ctx, selectUserCols+`WHERE LOWER(u.email) = $1 AND u.deleted_at IS NULL LIMIT 1`, norm)
	return scanUser(row)
}

func (r *UserRepo) GetByEmailIncludingDeleted(ctx context.Context, email string) (*domain.User, error) {
	norm := strings.ToLower(strings.TrimSpace(email))
	row := r.pool.QueryRow(ctx, selectUserCols+`WHERE LOWER(u.email) = $1 LIMIT 1`, norm)
	return scanUser(row)
}

func (r *UserRepo) GetByFirebaseID(ctx context.Context, firebaseID string) (*domain.User, error) {
	row := r.pool.QueryRow(ctx, selectUserCols+`WHERE u.firebase_id = $1 AND u.deleted_at IS NULL LIMIT 1`, firebaseID)
	return scanUser(row)
}

func (r *UserRepo) GetByStripeCustomerID(ctx context.Context, stripeID string) (*domain.User, error) {
	row := r.pool.QueryRow(ctx, selectUserCols+`WHERE u.stripe_customer_id = $1 AND u.deleted_at IS NULL LIMIT 1`, stripeID)
	return scanUser(row)
}

// GetMeWithDetails fetches the user, master profile ID, and optional device row in a single LEFT JOIN.
func (r *UserRepo) GetMeWithDetails(ctx context.Context, firebaseID, deviceID string) (*domain.User, error) {
	const query = `
		SELECT u.id,
		       COALESCE(u.firebase_id, ''),
		       u.email,
		       COALESCE(u.first_name, ''),
		       COALESCE(u.last_name, ''),
		       u.user_ai_name,
		       u.avatar,
		       u.bio,
		       COALESCE(u.status, 'active'),
		       COALESCE(u.role, 'user'),
		       COALESCE(u.provider, 'system_email_firebase'),
		       COALESCE(u.provider_id, ''),
		       COALESCE(u.accepted_terms, false),
		       COALESCE(u.has_taken_questionnaire, false),
		       COALESCE(u.has_user_onboarded, false),
		       COALESCE(u.selected_career_paths, '[]'::jsonb),
		       COALESCE(u.selected_interests, '[]'::jsonb),
		       COALESCE(u.user_metadata, '{}'::jsonb),
		       COALESCE(u.stripe_customer_id, ''),
		       COALESCE(u.subscription_status, 'free'),
		       COALESCE(u.created_at, 0),
		       COALESCE(u.updated_at, COALESCE(u.created_at, 0)),
		       u.deleted_at,
		       COALESCE(u.deleted_by, ''),
		       p.id,
		       d.id,
		       d.device_id,
		       d.device_name,
		       d.device_type,
		       d.device_model,
		       d.device_os_version,
		       d.app_version,
		       d.fcm_token,
		       d.is_active,
		       d.last_active_at,
		       d.settings,
		       d.notification_preferences
		FROM users u
		LEFT JOIN user_profiles p ON p.user_id = u.id
		LEFT JOIN user_devices d ON d.user_id = u.id AND $2 <> '' AND d.device_id = $2
		WHERE u.firebase_id = $1 AND u.deleted_at IS NULL
		LIMIT 1
	`
	var u domain.User
	var rawSubStatus string
	var careerPathsRaw, interestsRaw, metaRaw []byte
	var deletedAt *time.Time
	var profileID *int64

	var devRowID *int64
	var devID, devName, devType, devModel, devOS, devApp, devFCM *string
	var devActive *bool
	var devLastActive *int64
	var devSettingsRaw, devNotifRaw []byte

	err := r.pool.QueryRow(ctx, query, firebaseID, deviceID).Scan(
		&u.ID,
		&u.FirebaseID,
		&u.Email,
		&u.FirstName,
		&u.LastName,
		&u.UserAIName,
		&u.Avatar,
		&u.Bio,
		&u.Status,
		&u.Role,
		&u.Provider,
		&u.ProviderID,
		&u.AcceptedTerms,
		&u.HasTakenQuestionnaire,
		&u.HasUserOnboarded,
		&careerPathsRaw,
		&interestsRaw,
		&metaRaw,
		&u.StripeCustomerID,
		&rawSubStatus,
		&u.CreatedAt,
		&u.UpdatedAt,
		&deletedAt,
		&u.DeletedBy,
		&profileID,
		&devRowID,
		&devID,
		&devName,
		&devType,
		&devModel,
		&devOS,
		&devApp,
		&devFCM,
		&devActive,
		&devLastActive,
		&devSettingsRaw,
		&devNotifRaw,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}

	u.SubscriptionStatus = strings.ToLower(strings.TrimSpace(rawSubStatus))
	u.DeletedAt = deletedAt
	u.SelectedCareerPaths = decodeStringSliceJSON(careerPathsRaw)
	u.SelectedInterests = decodeStringSliceJSON(interestsRaw)
	u.UserMetadata = decodeMapJSON(metaRaw)
	u.ProfileID = profileID

	if devRowID != nil && devID != nil {
		active := true
		if devActive != nil {
			active = *devActive
		}
		var lastActive int64
		if devLastActive != nil {
			lastActive = *devLastActive
		}
		u.Device = &domain.UserDevice{
			ID:                      *devRowID,
			UserID:                  u.ID,
			DeviceID:                *devID,
			DeviceName:              devName,
			DeviceType:              devType,
			DeviceModel:             devModel,
			DeviceOSVersion:         devOS,
			AppVersion:              devApp,
			FCMToken:                devFCM,
			IsActive:                active,
			LastActiveAt:            lastActive,
			Settings:                decodeMapJSON(devSettingsRaw),
			NotificationPreferences: decodeMapJSON(devNotifRaw),
		}
	}

	return &u, nil
}

// EnsureMasterProfile idempotently creates a skeleton user_profiles row if missing (concurrency-safe).
func (r *UserRepo) EnsureMasterProfile(ctx context.Context, user *domain.User) (int64, error) {
	nowUnix := time.Now().UTC().Unix()
	actor := domain.TruncateAuditActor(user.FullName(), domain.MaxAuditActorRunes)

	const insertQuery = `
		INSERT INTO user_profiles (
			user_id, email, full_name, skills,
			created_at, updated_at, created_by, last_modified_by
		) VALUES (
			$1, $2, $3, '[]'::jsonb,
			$4, $4, $5, $5
		)
		ON CONFLICT (user_id) DO NOTHING
		RETURNING id
	`
	var id int64
	err := r.pool.QueryRow(ctx, insertQuery,
		user.ID,
		strings.ToLower(strings.TrimSpace(user.Email)),
		user.FullName(),
		nowUnix,
		actor,
	).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, err
	}
	// Another concurrent request created the profile first; fetch its ID.
	err = r.pool.QueryRow(ctx, `SELECT id FROM user_profiles WHERE user_id = $1 LIMIT 1`, user.ID).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, nil
}

func (r *UserRepo) Create(ctx context.Context, user *domain.User) (*domain.User, error) {
	const query = `
		INSERT INTO users (
			email, first_name, last_name, firebase_id, status, role,
			provider, provider_id, accepted_terms, has_taken_questionnaire,
			has_user_onboarded, verified_at, subscription_status, user_metadata,
			created_at, updated_at, created_by, last_modified_by
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, NULLIF($8, ''), $9, false,
			false, NOW() AT TIME ZONE 'UTC', 'free', COALESCE($12::jsonb, '{}'::jsonb),
			$10, $10, $11, $11
		)
		RETURNING id
	`
	status := user.Status
	if status == "" {
		status = domain.UserStatusActive
	}
	role := user.Role
	if role == "" {
		role = "user"
	}
	provider := user.Provider
	if provider == "" {
		provider = domain.ProviderEmail
	}
	nowUnix := time.Now().UTC().Unix()
	actor := domain.TruncateAuditActor(user.FullName(), domain.MaxAuditActorRunes)

	meta := user.UserMetadata
	if meta == nil {
		meta = map[string]any{}
	}
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return nil, fmt.Errorf("marshal user_metadata: %w", err)
	}

	var id int64
	err = r.pool.QueryRow(ctx, query,
		strings.ToLower(strings.TrimSpace(user.Email)),
		user.FirstName,
		user.LastName,
		user.FirebaseID,
		status,
		role,
		provider,
		user.ProviderID,
		user.AcceptedTerms,
		nowUnix,
		actor,
		string(metaJSON),
	).Scan(&id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, domain.ErrUserAlreadyExists
		}
		return nil, err
	}

	created := *user
	created.ID = id
	created.Status = status
	created.Role = role
	created.Provider = provider
	created.SubscriptionStatus = "free"
	created.CreatedAt = nowUnix
	created.UpdatedAt = nowUnix
	if created.SelectedCareerPaths == nil {
		created.SelectedCareerPaths = []string{}
	}
	if created.SelectedInterests == nil {
		created.SelectedInterests = []string{}
	}
	if created.UserMetadata == nil {
		created.UserMetadata = map[string]any{}
	}
	return &created, nil
}

func (r *UserRepo) UpdateFirebaseID(ctx context.Context, userID int64, firebaseID string) error {
	nowUnix := time.Now().UTC().Unix()
	_, err := r.pool.Exec(ctx,
		`UPDATE users SET firebase_id = $1, updated_at = $2, last_modified_by = 'system' WHERE id = $3`,
		firebaseID, nowUnix, userID,
	)
	return err
}

// UpdateUserAndSyncProfile atomically patches users and surgically updates user_profiles.full_name/email
// inside one transaction without touching work_experiences or education_history.
func (r *UserRepo) UpdateUserAndSyncProfile(
	ctx context.Context,
	userID int64,
	patch domain.UserPatch,
	syncProfile bool,
	fullName, email, actor string,
	nowUnix int64,
) (*domain.User, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin update user tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	setClauses := make([]string, 0, 12)
	args := make([]any, 0, 14)
	argIdx := 1

	addField := func(col string, val any) {
		setClauses = append(setClauses, fmt.Sprintf("%s = $%d", col, argIdx))
		args = append(args, val)
		argIdx++
	}

	if patch.Email != nil {
		addField("email", *patch.Email)
	}
	if patch.FirstName != nil {
		addField("first_name", *patch.FirstName)
	}
	if patch.LastName != nil {
		addField("last_name", *patch.LastName)
	}
	if patch.Avatar != nil {
		addField("avatar", *patch.Avatar)
	}
	if patch.Bio != nil {
		addField("bio", *patch.Bio)
	}
	if patch.HasTakenQuestionnaire != nil {
		addField("has_taken_questionnaire", *patch.HasTakenQuestionnaire)
	}
	if patch.HasUserOnboarded != nil {
		addField("has_user_onboarded", *patch.HasUserOnboarded)
	}
	if patch.SelectedInterests != nil {
		raw, err := json.Marshal(*patch.SelectedInterests)
		if err != nil {
			return nil, fmt.Errorf("marshal selected_interests: %w", err)
		}
		setClauses = append(setClauses, fmt.Sprintf("selected_interests = $%d::jsonb", argIdx))
		args = append(args, string(raw))
		argIdx++
	}
	if patch.SelectedCareerPaths != nil {
		raw, err := json.Marshal(*patch.SelectedCareerPaths)
		if err != nil {
			return nil, fmt.Errorf("marshal selected_career_paths: %w", err)
		}
		setClauses = append(setClauses, fmt.Sprintf("selected_career_paths = $%d::jsonb", argIdx))
		args = append(args, string(raw))
		argIdx++
	}

	safeActor := domain.TruncateAuditActor(actor, domain.MaxAuditActorRunes)
	addField("updated_at", nowUnix)
	addField("last_modified_by", safeActor)

	args = append(args, userID)
	updateSQL := fmt.Sprintf(`
		UPDATE users
		SET %s
		WHERE id = $%d AND deleted_at IS NULL
		RETURNING id,
		          COALESCE(firebase_id, ''),
		          email,
		          COALESCE(first_name, ''),
		          COALESCE(last_name, ''),
		          user_ai_name,
		          avatar,
		          bio,
		          COALESCE(status, 'active'),
		          COALESCE(role, 'user'),
		          COALESCE(provider, 'system_email_firebase'),
		          COALESCE(provider_id, ''),
		          COALESCE(accepted_terms, false),
		          COALESCE(has_taken_questionnaire, false),
		          COALESCE(has_user_onboarded, false),
		          COALESCE(selected_career_paths, '[]'::jsonb),
		          COALESCE(selected_interests, '[]'::jsonb),
		          COALESCE(user_metadata, '{}'::jsonb),
		          COALESCE(stripe_customer_id, ''),
		          COALESCE(subscription_status, 'free'),
		          COALESCE(created_at, 0),
		          COALESCE(updated_at, COALESCE(created_at, 0)),
		          deleted_at,
		          COALESCE(deleted_by, '')
	`, strings.Join(setClauses, ", "), argIdx)

	updated, err := scanUser(tx.QueryRow(ctx, updateSQL, args...))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, domain.ErrUserAlreadyExists
		}
		return nil, err
	}

	if syncProfile {
		if _, err := tx.Exec(ctx, `
			UPDATE user_profiles
			SET full_name = $1,
			    email = $2,
			    updated_at = $3,
			    last_modified_by = $4
			WHERE user_id = $5
		`, fullName, email, nowUnix, safeActor, userID); err != nil {
			return nil, fmt.Errorf("sync user_profiles name/email: %w", err)
		}
	}

	var profileID *int64
	var pid int64
	if err := tx.QueryRow(ctx, `SELECT id FROM user_profiles WHERE user_id = $1 LIMIT 1`, userID).Scan(&pid); err == nil {
		profileID = &pid
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	updated.ProfileID = profileID

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit update user tx: %w", err)
	}
	return updated, nil
}

func (r *UserRepo) SoftDelete(ctx context.Context, userID int64, deletedBy, actor string, nowUnix int64) error {
	safeActor := domain.TruncateAuditActor(actor, domain.MaxAuditActorRunes)
	safeDeletedBy := domain.TruncateAuditActor(deletedBy, 150)

	tag, err := r.pool.Exec(ctx, `
		UPDATE users
		SET status = 'deleted',
		    subscription_status = 'cancelled',
		    deleted_at = NOW() AT TIME ZONE 'UTC',
		    deleted_by = $2,
		    updated_at = $3,
		    last_modified_by = $4
		WHERE id = $1 AND deleted_at IS NULL
	`, userID, safeDeletedBy, nowUnix, safeActor)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrUserNotFound
	}
	return nil
}

func (r *UserRepo) RestoreActive(ctx context.Context, userID int64) error {
	nowUnix := time.Now().UTC().Unix()
	_, err := r.pool.Exec(ctx, `
		UPDATE users
		SET status = 'active',
		    deleted_at = NULL,
		    deleted_by = NULL,
		    updated_at = $2,
		    last_modified_by = 'system'
		WHERE id = $1
	`, userID, nowUnix)
	return err
}

func (r *UserRepo) ResetAndRestore(ctx context.Context, userID int64) error {
	nowUnix := time.Now().UTC().Unix()
	_, err := r.pool.Exec(ctx, `
		UPDATE users
		SET status = 'active',
		    subscription_status = 'free',
		    stripe_customer_id = NULL,
		    selected_career_paths = '[]'::jsonb,
		    selected_interests = '[]'::jsonb,
		    deleted_at = NULL,
		    deleted_by = NULL,
		    updated_at = $2,
		    last_modified_by = 'system'
		WHERE id = $1
	`, userID, nowUnix)
	return err
}

// GetCompletionSummary runs a single lightweight query against core-api's own tables + completionFlags projection.
func (r *UserRepo) GetCompletionSummary(ctx context.Context, firebaseID string) (*domain.CompletionSummary, error) {
	const query = `
		SELECT
			(COALESCE(u.avatar, '') <> '') AS has_avatar,
			COALESCE(u.has_taken_questionnaire, false) AS has_taken_questionnaire,
			COALESCE(u.user_metadata->'completionFlags', '{}'::jsonb) AS completion_flags,
			EXISTS (
				SELECT 1 FROM user_profiles p
				WHERE p.user_id = u.id
				  AND (
				    COALESCE(p.professional_summary, '') <> ''
				    OR EXISTS (SELECT 1 FROM work_experiences w WHERE w.profile_id = p.id)
				  )
			) AS has_profile_data,
			EXISTS (
				SELECT 1 FROM cv_versions c
				JOIN user_profiles p ON p.id = c.profile_id
				WHERE p.user_id = u.id
			) AS has_cv_versions
		FROM users u
		WHERE u.firebase_id = $1 AND u.deleted_at IS NULL
		LIMIT 1
	`
	var summary domain.CompletionSummary
	var flagsRaw []byte

	err := r.pool.QueryRow(ctx, query, firebaseID).Scan(
		&summary.HasAvatar,
		&summary.HasTakenQuestionnaire,
		&flagsRaw,
		&summary.HasProfileData,
		&summary.HasCVVersions,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}

	flags := map[string]bool{}
	if len(flagsRaw) > 0 {
		var rawMap map[string]any
		if err := json.Unmarshal(flagsRaw, &rawMap); err == nil {
			for k, v := range rawMap {
				if b, ok := v.(bool); ok {
					flags[k] = b
				}
			}
		}
	}
	summary.Flags = flags
	return &summary, nil
}

// SetCompletionFlag atomically sets a single boolean flag inside users.user_metadata->'completionFlags'
// while preserving all other user_metadata keys (e.g. autofill).
func (r *UserRepo) SetCompletionFlag(ctx context.Context, userID int64, flag string, completed bool, nowUnix int64) error {
	const query = `
		UPDATE users
		SET user_metadata = jsonb_set(
		      jsonb_set(
		        CASE WHEN jsonb_typeof(user_metadata) = 'object' THEN user_metadata ELSE '{}'::jsonb END,
		        '{completionFlags}',
		        CASE WHEN jsonb_typeof(user_metadata->'completionFlags') = 'object' THEN user_metadata->'completionFlags' ELSE '{}'::jsonb END,
		        true
		      ),
		      ARRAY['completionFlags', $2::text],
		      to_jsonb($3::boolean),
		      true
		    ),
		    updated_at = $4,
		    last_modified_by = 'system'
		WHERE id = $1 AND deleted_at IS NULL
	`
	tag, err := r.pool.Exec(ctx, query, userID, flag, completed, nowUnix)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrUserNotFound
	}
	return nil
}

// UpdateBilling updates users.subscription_status and/or users.stripe_customer_id for an active user.
// Empty values leave the corresponding column untouched.
func (r *UserRepo) UpdateBilling(ctx context.Context, userID int64, subscriptionStatus, stripeCustomerID, actor string, nowUnix int64) (*domain.User, error) {
	statusVal := strings.ToLower(strings.TrimSpace(subscriptionStatus))
	stripeVal := strings.TrimSpace(stripeCustomerID)
	safeActor := domain.TruncateAuditActor(actor, domain.MaxAuditActorRunes)
	if safeActor == "" {
		safeActor = "billing-service"
	}

	const query = `
		UPDATE users
		SET subscription_status = COALESCE(NULLIF($2, ''), subscription_status),
		    stripe_customer_id = COALESCE(NULLIF($3, ''), stripe_customer_id),
		    updated_at = $4,
		    last_modified_by = $5
		WHERE id = $1 AND deleted_at IS NULL
	`
	tag, err := r.pool.Exec(ctx, query, userID, statusVal, stripeVal, nowUnix, safeActor)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, domain.ErrUserNotFound
	}
	return r.GetByID(ctx, userID)
}
