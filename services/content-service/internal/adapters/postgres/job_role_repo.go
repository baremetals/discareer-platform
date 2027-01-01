package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"discareer.co.uk/content-service/internal/domain"
)

type JobRoleRepo struct {
	pool *pgxpool.Pool
}

func NewJobRoleRepo(pool *pgxpool.Pool) *JobRoleRepo {
	return &JobRoleRepo{pool: pool}
}

const jobRoleSelectBase = `
	SELECT
		jr.id,
		jr.title,
		COALESCE(jr.description, ''),
		jr.alias_titles,
		COALESCE(jr.average_starting_salary, ''),
		COALESCE(jr.average_experienced_salary, ''),
		jr.education_requirements,
		jr.skills,
		jr.related_careers,
		COALESCE(jr.progress_paths, ''),
		COALESCE(jr.complexity_level, ''),
		jr.career_path_id,
		cp.id,
		COALESCE(cp.name, ''),
		cp.description,
		cp.category
	FROM job_roles jr
	JOIN career_paths cp ON cp.id = jr.career_path_id
`

func buildJobRoleWhere(criteria domain.JobRoleCriteria) (string, []any) {
	clauses := make([]string, 0, 4)
	args := make([]any, 0, 4)
	argPos := 1

	if criteria.CareerPathID != nil {
		clauses = append(clauses, fmt.Sprintf("jr.career_path_id = $%d", argPos))
		args = append(args, *criteria.CareerPathID)
		argPos++
	}
	if criteria.CareerPathName != "" {
		clauses = append(clauses, fmt.Sprintf("cp.name = $%d", argPos))
		args = append(args, criteria.CareerPathName)
		argPos++
	}
	if criteria.SearchTerm != "" {
		pattern := "%" + criteria.SearchTerm + "%"
		clauses = append(clauses, fmt.Sprintf("(jr.title ILIKE $%d OR jr.description ILIKE $%d)", argPos, argPos))
		args = append(args, pattern)
		argPos++
	}
	if len(criteria.ComplexityLevels) > 0 {
		clauses = append(clauses, fmt.Sprintf("jr.complexity_level = ANY($%d::text[])", argPos))
		args = append(args, criteria.ComplexityLevels)
	}

	if len(clauses) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(clauses, " AND "), args
}

// allowedJobRoleSortColumn strictly whitelists sortable SQL columns to prevent SQL injection.
func allowedJobRoleSortColumn(sortBy string) string {
	switch strings.ToLower(strings.TrimSpace(sortBy)) {
	case "id":
		return "jr.id"
	case "title":
		return "jr.title"
	case "created_at", "createdat":
		return "jr.created_at"
	case "updated_at", "updatedat":
		return "jr.updated_at"
	case "complexity_level", "complexitylevel":
		return "jr.complexity_level"
	case "average_starting_salary", "averagestartingsalary":
		return "jr.average_starting_salary"
	case "average_experienced_salary", "averageexperiencedsalary":
		return "jr.average_experienced_salary"
	default:
		return "jr.average_experienced_salary"
	}
}

func (r *JobRoleRepo) ListAllFiltered(ctx context.Context, criteria domain.JobRoleCriteria) ([]domain.JobRole, error) {
	whereSQL, args := buildJobRoleWhere(criteria)
	rows, err := r.pool.Query(ctx, jobRoleSelectBase+whereSQL+" ORDER BY jr.id ASC", args...)
	if err != nil {
		return nil, fmt.Errorf("list all filtered job roles: %w", err)
	}
	defer rows.Close()
	return scanJobRoles(rows)
}

func (r *JobRoleRepo) ListPaginatedFiltered(ctx context.Context, criteria domain.JobRoleCriteria, sortBy, sortOrder string, page, limit int) ([]domain.JobRole, int, error) {
	whereSQL, args := buildJobRoleWhere(criteria)

	var total int
	countSQL := `SELECT count(*) FROM job_roles jr JOIN career_paths cp ON cp.id = jr.career_path_id` + whereSQL
	if err := r.pool.QueryRow(ctx, countSQL, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count filtered job roles: %w", err)
	}

	sortCol := allowedJobRoleSortColumn(sortBy)
	orderClause := fmt.Sprintf(" ORDER BY %s ASC NULLS FIRST, jr.id ASC", sortCol)
	if strings.EqualFold(strings.TrimSpace(sortOrder), "desc") {
		orderClause = fmt.Sprintf(" ORDER BY %s DESC NULLS LAST, jr.id DESC", sortCol)
	}

	offset := (page - 1) * limit
	limitPos := len(args) + 1
	offsetPos := len(args) + 2
	querySQL := jobRoleSelectBase + whereSQL + orderClause + fmt.Sprintf(" LIMIT $%d OFFSET $%d", limitPos, offsetPos)
	queryArgs := append(append([]any(nil), args...), limit, offset)

	rows, err := r.pool.Query(ctx, querySQL, queryArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list paginated job roles: %w", err)
	}
	defer rows.Close()

	items, err := scanJobRoles(rows)
	if err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func (r *JobRoleRepo) GetByIDs(ctx context.Context, ids []int64) ([]domain.JobRole, error) {
	if len(ids) == 0 {
		return []domain.JobRole{}, nil
	}
	rows, err := r.pool.Query(ctx, jobRoleSelectBase+` WHERE jr.id = ANY($1::bigint[])`, ids)
	if err != nil {
		return nil, fmt.Errorf("get job roles by ids: %w", err)
	}
	defer rows.Close()
	return scanJobRoles(rows)
}

func scanJobRoles(rows pgx.Rows) ([]domain.JobRole, error) {
	items := make([]domain.JobRole, 0)
	for rows.Next() {
		var (
			role          domain.JobRole
			rawAliases    []byte
			rawEdu        []byte
			rawSkills     []byte
			rawRelated    []byte
			cpDesc, cpCat sql.NullString
		)
		if err := rows.Scan(
			&role.ID,
			&role.Title,
			&role.Description,
			&rawAliases,
			&role.AverageStartingSalary,
			&role.AverageExperiencedSalary,
			&rawEdu,
			&rawSkills,
			&rawRelated,
			&role.ProgressPaths,
			&role.ComplexityLevel,
			&role.CareerPathID,
			&role.CareerPath.ID,
			&role.CareerPath.Name,
			&cpDesc,
			&cpCat,
		); err != nil {
			return nil, fmt.Errorf("scan job role: %w", err)
		}
		role.AliasTitles = decodeJSONStringSlice(rawAliases)
		role.EducationRequirements = decodeJSONStringSlice(rawEdu)
		role.Skills = decodeJSONStringSlice(rawSkills)
		role.RelatedCareers = decodeJSONStringSlice(rawRelated)
		if cpDesc.Valid {
			d := cpDesc.String
			role.CareerPath.Description = &d
		}
		if cpCat.Valid {
			c := cpCat.String
			role.CareerPath.Category = &c
		}
		items = append(items, role)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate job roles: %w", err)
	}
	return items, nil
}

func decodeJSONStringSlice(raw []byte) []string {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var slice []string
	if err := json.Unmarshal(raw, &slice); err == nil {
		return slice
	}
	var single string
	if err := json.Unmarshal(raw, &single); err == nil && strings.TrimSpace(single) != "" {
		parts := strings.Split(single, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if trimmed := strings.TrimSpace(p); trimmed != "" {
				out = append(out, trimmed)
			}
		}
		return out
	}
	return nil
}
