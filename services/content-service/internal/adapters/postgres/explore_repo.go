package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"discareer.co.uk/content-service/internal/domain"
)

type ExploreRepo struct {
	pool *pgxpool.Pool
}

func NewExploreRepo(pool *pgxpool.Pool) *ExploreRepo {
	return &ExploreRepo{pool: pool}
}

func (r *ExploreRepo) ListIndustries(ctx context.Context, page, limit int) ([]domain.Industry, int, error) {
	var total int
	if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM industries`).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count industries: %w", err)
	}

	offset := (page - 1) * limit
	rows, err := r.pool.Query(ctx,
		`SELECT id, name, COALESCE(description, '') FROM industries ORDER BY id ASC LIMIT $1 OFFSET $2`,
		limit, offset,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("list industries: %w", err)
	}
	defer rows.Close()

	items := make([]domain.Industry, 0)
	for rows.Next() {
		var ind domain.Industry
		if err := rows.Scan(&ind.ID, &ind.Name, &ind.Description); err != nil {
			return nil, 0, fmt.Errorf("scan industry: %w", err)
		}
		items = append(items, ind)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate industries: %w", err)
	}
	return items, total, nil
}

func (r *ExploreRepo) GetIndustryByID(ctx context.Context, id int64) (*domain.Industry, error) {
	var ind domain.Industry
	err := r.pool.QueryRow(ctx,
		`SELECT id, name, COALESCE(description, '') FROM industries WHERE id = $1`,
		id,
	).Scan(&ind.ID, &ind.Name, &ind.Description)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get industry by id: %w", err)
	}
	return &ind, nil
}

func (r *ExploreRepo) ListCareerPaths(ctx context.Context, page, limit int) ([]domain.CareerPath, int, error) {
	var total int
	if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM career_paths`).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count career_paths: %w", err)
	}

	offset := (page - 1) * limit
	rows, err := r.pool.Query(ctx,
		`SELECT id, name, description, category FROM career_paths ORDER BY id ASC LIMIT $1 OFFSET $2`,
		limit, offset,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("list career_paths: %w", err)
	}
	defer rows.Close()

	items := make([]domain.CareerPath, 0)
	for rows.Next() {
		var (
			cp   domain.CareerPath
			desc sql.NullString
			cat  sql.NullString
		)
		if err := rows.Scan(&cp.ID, &cp.Name, &desc, &cat); err != nil {
			return nil, 0, fmt.Errorf("scan career_path: %w", err)
		}
		if desc.Valid {
			d := desc.String
			cp.Description = &d
		}
		if cat.Valid {
			c := cat.String
			cp.Category = &c
		}
		items = append(items, cp)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate career_paths: %w", err)
	}
	return items, total, nil
}

func (r *ExploreRepo) GetCareerPathByID(ctx context.Context, id int64) (*domain.CareerPath, error) {
	var (
		cp   domain.CareerPath
		desc sql.NullString
		cat  sql.NullString
	)
	err := r.pool.QueryRow(ctx,
		`SELECT id, name, description, category FROM career_paths WHERE id = $1`,
		id,
	).Scan(&cp.ID, &cp.Name, &desc, &cat)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get career_path by id: %w", err)
	}
	if desc.Valid {
		d := desc.String
		cp.Description = &d
	}
	if cat.Valid {
		c := cat.String
		cp.Category = &c
	}
	return &cp, nil
}

func (r *ExploreRepo) ListInterests(ctx context.Context) ([]domain.Interest, error) {
	rows, err := r.pool.Query(ctx, `SELECT id, category, subcategory FROM interests ORDER BY id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list interests: %w", err)
	}
	defer rows.Close()

	items := make([]domain.Interest, 0)
	for rows.Next() {
		var (
			in     domain.Interest
			rawSub []byte
		)
		if err := rows.Scan(&in.ID, &in.Category, &rawSub); err != nil {
			return nil, fmt.Errorf("scan interest: %w", err)
		}
		var sub []any
		if len(rawSub) > 0 {
			if err := json.Unmarshal(rawSub, &sub); err != nil {
				sub = []any{}
			}
		}
		if sub == nil {
			sub = []any{}
		}
		in.Subcategory = sub
		items = append(items, in)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate interests: %w", err)
	}
	return items, nil
}
