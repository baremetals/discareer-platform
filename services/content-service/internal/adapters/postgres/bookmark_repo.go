package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"discareer.co.uk/content-service/internal/domain"
)

type BookmarkRepo struct {
	pool *pgxpool.Pool
}

func NewBookmarkRepo(pool *pgxpool.Pool) *BookmarkRepo {
	return &BookmarkRepo{pool: pool}
}

func (r *BookmarkRepo) Create(ctx context.Context, userID int64, input domain.CreateBookmarkInput, createdBy string) (*domain.Bookmark, error) {
	now := time.Now().UTC().Unix()
	author := domain.TruncateAuditAuthor(createdBy)

	var (
		bm      domain.Bookmark
		docID   sql.NullString
		updated sql.NullInt64
	)
	err := r.pool.QueryRow(ctx, `
		INSERT INTO bookmarks (user_id, item_id, item_type, article_document_id, created_at, updated_at, created_by, last_modified_by)
		VALUES ($1, $2, $3::bookmark_type, $4, $5, $6, $7, $8)
		RETURNING id, user_id, item_id, item_type::text, article_document_id, created_at, updated_at
	`, userID, input.ItemID, input.ItemType, input.ArticleDocumentID, now, now, author, author).Scan(
		&bm.ID, &bm.UserID, &bm.ItemID, &bm.ItemType, &docID, &bm.CreatedAt, &updated,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, domain.ErrAlreadyBookmarked
		}
		return nil, fmt.Errorf("create bookmark: %w", err)
	}
	if docID.Valid {
		d := docID.String
		bm.ArticleDocumentID = &d
	}
	if updated.Valid {
		u := updated.Int64
		bm.UpdatedAt = &u
	}
	return &bm, nil
}

func (r *BookmarkRepo) GetByID(ctx context.Context, id int64) (*domain.Bookmark, error) {
	var (
		bm      domain.Bookmark
		docID   sql.NullString
		updated sql.NullInt64
	)
	err := r.pool.QueryRow(ctx, `
		SELECT id, user_id, item_id, item_type::text, article_document_id, created_at, updated_at
		FROM bookmarks
		WHERE id = $1
	`, id).Scan(&bm.ID, &bm.UserID, &bm.ItemID, &bm.ItemType, &docID, &bm.CreatedAt, &updated)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get bookmark by id: %w", err)
	}
	if docID.Valid {
		d := docID.String
		bm.ArticleDocumentID = &d
	}
	if updated.Valid {
		u := updated.Int64
		bm.UpdatedAt = &u
	}
	return &bm, nil
}

func (r *BookmarkRepo) ListByUserAndType(ctx context.Context, userID int64, itemType string, page, limit int) ([]domain.Bookmark, int, error) {
	var total int
	if err := r.pool.QueryRow(ctx,
		`SELECT count(*) FROM bookmarks WHERE user_id = $1 AND item_type = $2::bookmark_type`,
		userID, itemType,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count bookmarks: %w", err)
	}

	offset := (page - 1) * limit
	rows, err := r.pool.Query(ctx, `
		SELECT id, user_id, item_id, item_type::text, article_document_id, created_at, updated_at
		FROM bookmarks
		WHERE user_id = $1 AND item_type = $2::bookmark_type
		ORDER BY created_at DESC, id DESC
		LIMIT $3 OFFSET $4
	`, userID, itemType, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list bookmarks: %w", err)
	}
	defer rows.Close()

	items := make([]domain.Bookmark, 0)
	for rows.Next() {
		var (
			bm      domain.Bookmark
			docID   sql.NullString
			updated sql.NullInt64
		)
		if err := rows.Scan(&bm.ID, &bm.UserID, &bm.ItemID, &bm.ItemType, &docID, &bm.CreatedAt, &updated); err != nil {
			return nil, 0, fmt.Errorf("scan bookmark: %w", err)
		}
		if docID.Valid {
			d := docID.String
			bm.ArticleDocumentID = &d
		}
		if updated.Valid {
			u := updated.Int64
			bm.UpdatedAt = &u
		}
		items = append(items, bm)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate bookmarks: %w", err)
	}
	return items, total, nil
}

func (r *BookmarkRepo) Exists(ctx context.Context, userID, itemID int64, itemType string) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM bookmarks
			WHERE user_id = $1 AND item_id = $2 AND item_type = $3::bookmark_type
		)
	`, userID, itemID, itemType).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check bookmark exists: %w", err)
	}
	return exists, nil
}

func (r *BookmarkRepo) DeleteByID(ctx context.Context, id int64) (bool, error) {
	tag, err := r.pool.Exec(ctx, `DELETE FROM bookmarks WHERE id = $1`, id)
	if err != nil {
		return false, fmt.Errorf("delete bookmark by id: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *BookmarkRepo) DeleteByUserAndItem(ctx context.Context, userID, itemID int64, itemType string) (bool, error) {
	tag, err := r.pool.Exec(ctx, `
		DELETE FROM bookmarks
		WHERE user_id = $1 AND item_id = $2 AND item_type = $3::bookmark_type
	`, userID, itemID, itemType)
	if err != nil {
		return false, fmt.Errorf("delete bookmark by item: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// GetArticleBookmarkKeys returns BOTH non-empty article_document_id strings and stringified item_id
// values so Sanity string _ids and legacy integer IDs both match isBookmarked (Appraisal #1).
func (r *BookmarkRepo) GetArticleBookmarkKeys(ctx context.Context, userID int64) (map[string]struct{}, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT item_id, article_document_id
		FROM bookmarks
		WHERE user_id = $1 AND item_type = 'article'::bookmark_type
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list article bookmark keys: %w", err)
	}
	defer rows.Close()

	keys := make(map[string]struct{})
	for rows.Next() {
		var (
			itemID int64
			docID  sql.NullString
		)
		if err := rows.Scan(&itemID, &docID); err != nil {
			return nil, fmt.Errorf("scan article bookmark key: %w", err)
		}
		keys[strconv.FormatInt(itemID, 10)] = struct{}{}
		if docID.Valid {
			if trimmed := strings.TrimSpace(docID.String); trimmed != "" {
				keys[trimmed] = struct{}{}
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate article bookmark keys: %w", err)
	}
	return keys, nil
}

func (r *BookmarkRepo) RecommendationExists(ctx context.Context, id int64) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM recommendations WHERE id = $1)`, id).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check recommendation exists: %w", err)
	}
	return exists, nil
}

func (r *BookmarkRepo) GetRecommendationSummariesByIDs(ctx context.Context, ids []int64) ([]domain.RecommendationSummary, error) {
	if len(ids) == 0 {
		return []domain.RecommendationSummary{}, nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT id, user_id, title, COALESCE(description, ''), image_url, COALESCE(site_name, ''), COALESCE(endorsement_count, 0)
		FROM recommendations
		WHERE id = ANY($1::bigint[])
	`, ids)
	if err != nil {
		return nil, fmt.Errorf("get recommendation summaries: %w", err)
	}
	defer rows.Close()

	out := make([]domain.RecommendationSummary, 0, len(ids))
	for rows.Next() {
		var (
			rec domain.RecommendationSummary
			img sql.NullString
		)
		if err := rows.Scan(&rec.ID, &rec.UserID, &rec.Title, &rec.Description, &img, &rec.SiteName, &rec.EndorsementCount); err != nil {
			return nil, fmt.Errorf("scan recommendation summary: %w", err)
		}
		if img.Valid {
			s := img.String
			rec.ImageURL = &s
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate recommendation summaries: %w", err)
	}
	return out, nil
}

func (r *BookmarkRepo) GetEndorsedRecommendationIDs(ctx context.Context, userID int64, recommendationIDs []int64) (map[int64]struct{}, error) {
	if len(recommendationIDs) == 0 {
		return map[int64]struct{}{}, nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT recommendation_id
		FROM endorsements
		WHERE user_id = $1 AND recommendation_id = ANY($2::bigint[])
	`, userID, recommendationIDs)
	if err != nil {
		return nil, fmt.Errorf("get endorsed recommendation ids: %w", err)
	}
	defer rows.Close()

	out := make(map[int64]struct{})
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan endorsed recommendation id: %w", err)
		}
		out[id] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate endorsed recommendation ids: %w", err)
	}
	return out, nil
}
