package domain

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

const (
	DefaultPage         = 1
	DefaultLimit        = 10
	MaxLimit            = 100
	HighScoreThreshold  = 65.0
	MedScoreThreshold   = 40.0
	MaxAuditAuthorRunes = 50
)

// UserRef is the minimal read-only user identity resolved via core-api gRPC.
type UserRef struct {
	ID         int64
	FirebaseID string
	Email      string
	FirstName  string
	LastName   string
}

// Industry represents a row in the industries table.
type Industry struct {
	ID          int64
	Name        string
	Description string
}

// CareerPath represents a row in the career_paths table.
type CareerPath struct {
	ID          int64
	Name        string
	Description *string
	Category    *string
}

// Interest represents a row in the interests table.
type Interest struct {
	ID          int64
	Category    string
	Subcategory []any
}

// JobRole represents a row in job_roles joined with its career_path.
type JobRole struct {
	ID                       int64
	Title                    string
	Description              string
	AliasTitles              []string
	AverageStartingSalary    string
	AverageExperiencedSalary string
	EducationRequirements    []string
	Skills                   []string
	RelatedCareers           []string
	ProgressPaths            string
	ComplexityLevel          string
	CareerPathID             int64
	CareerPath               CareerPath
	IsBookmarked             bool
}

// JobRoleCriteria holds validated filter parameters for querying job_roles.
type JobRoleCriteria struct {
	CareerPathID     *int64
	CareerPathName   string
	SearchTerm       string
	ComplexityLevels []string
	UseScoreSorting  bool
}

// ListFilters mirrors legacy RequestFilters parsed from query params.
type ListFilters struct {
	Page      int
	Limit     int
	SortBy    string
	SortOrder string
	Filters   map[string]any
	Extras    map[string]any
}

// NormalizeBounds ensures Page >= 1 and 1 <= Limit <= 100.
func (f ListFilters) NormalizeBounds(defaultLimit int) ListFilters {
	if defaultLimit < 1 || defaultLimit > MaxLimit {
		defaultLimit = DefaultLimit
	}
	if f.Page < 1 {
		f.Page = DefaultPage
	}
	if f.Limit < 1 {
		f.Limit = defaultLimit
	}
	if f.Limit > MaxLimit {
		f.Limit = MaxLimit
	}
	order := strings.ToLower(strings.TrimSpace(f.SortOrder))
	if order != "asc" && order != "desc" {
		order = "asc"
	}
	f.SortOrder = order
	return f
}

// DetermineEligibleComplexity maps an assessment pathScore + criticalsMet into eligible complexity tiers.
func DetermineEligibleComplexity(pathScore float64, criticalsMet bool) []string {
	if !criticalsMet {
		return []string{"low"}
	}
	if pathScore >= HighScoreThreshold {
		return []string{"high", "medium", "low"}
	}
	if pathScore >= MedScoreThreshold {
		return []string{"medium", "low"}
	}
	return []string{"low"}
}

// BuildJobRoleCriteria translates RequestFilters into validated JobRoleCriteria matching legacy JobRoleService.
func BuildJobRoleCriteria(f ListFilters) (JobRoleCriteria, error) {
	var c JobRoleCriteria

	if f.Filters != nil {
		if rawID, ok := firstStringValue(f.Filters, "career_path_id", "careerPathId"); ok && rawID != "" {
			id, err := strconv.ParseInt(rawID, 10, 64)
			if err != nil || id <= 0 {
				return c, &ValidationError{Message: fmt.Sprintf("invalid careerPathId: %s", rawID)}
			}
			c.CareerPathID = &id
		}
		if term, ok := firstStringValue(f.Filters, "search_term", "searchTerm"); ok && term != "" {
			c.SearchTerm = term
		}
	}

	if f.Extras != nil {
		if rawScore, exists := f.Extras["pathScore"]; exists && rawScore != nil {
			c.UseScoreSorting = true
			if score, ok := parseFloatAny(rawScore); ok {
				criticalsMet := true
				if rawCrit, okCrit := f.Extras["criticalsMet"]; okCrit && rawCrit != nil {
					criticalsMet = strings.EqualFold(fmt.Sprint(rawCrit), "true")
				}
				c.ComplexityLevels = DetermineEligibleComplexity(score, criticalsMet)
			}
		}
		if c.CareerPathID == nil {
			if name, ok := firstStringValue(f.Extras, "careerPathName", "career_path_name"); ok && name != "" {
				c.CareerPathName = name
			}
		}
	}

	if !c.UseScoreSorting && f.Filters != nil {
		if comp, ok := firstStringValue(f.Filters, "complexity_level", "complexityLevel"); ok && comp != "" {
			comp = strings.ToLower(strings.TrimSpace(comp))
			switch comp {
			case "low", "medium", "high":
				c.ComplexityLevels = []string{comp}
			default:
				return c, &ValidationError{Message: fmt.Sprintf("Invalid complexity level: %s.", comp)}
			}
		}
	}

	return c, nil
}

// SortJobRolesByComplexityAndSalary reproduces legacy Python-side sorting when pathScore is provided:
// complexity order (high -> medium -> low), then average_experienced_salary descending.
func SortJobRolesByComplexityAndSalary(roles []JobRole) {
	rank := func(level string) int {
		switch strings.ToLower(strings.TrimSpace(level)) {
		case "high":
			return 0
		case "medium":
			return 1
		case "low":
			return 2
		default:
			return 3
		}
	}
	parseSalary := func(raw string) float64 {
		v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
		if err != nil {
			return 0
		}
		return v
	}

	sort.SliceStable(roles, func(i, j int) bool {
		ri, rj := rank(roles[i].ComplexityLevel), rank(roles[j].ComplexityLevel)
		if ri != rj {
			return ri < rj
		}
		return parseSalary(roles[i].AverageExperiencedSalary) > parseSalary(roles[j].AverageExperiencedSalary)
	})
}

// Article is the domain representation of a Sanity CMS article enriched with bookmark state.
type Article struct {
	ID           string
	Attributes   map[string]any
	IsBookmarked bool
}

// ArticlePage carries Strapi-compatible pagination metadata matching legacy sanity_service.py.
type ArticlePage struct {
	Data      []Article
	Page      int
	PageSize  int
	PageCount int
	Total     int
}

// Tag is the domain representation of a Sanity CMS tag.
type Tag struct {
	ID          int
	DocumentID  string
	Name        string
	Description *string
	CreatedAt   string
	UpdatedAt   string
	PublishedAt string
}

// TagPage carries Strapi-compatible pagination metadata matching legacy sanity_service.py.
type TagPage struct {
	Data  []Tag
	Total int
}

// ComputePageCount calculates clean ceiling page count for paginated responses.
func ComputePageCount(total, limit int) int {
	if total <= 0 || limit <= 0 {
		return 0
	}
	return (total + limit - 1) / limit
}

// TruncateAuditAuthor clamps audit column strings to VARCHAR(50) safely by rune count.
func TruncateAuditAuthor(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "system"
	}
	runes := []rune(s)
	if len(runes) <= MaxAuditAuthorRunes {
		return s
	}
	return string(runes[:MaxAuditAuthorRunes])
}

func firstStringValue(m map[string]any, keys ...string) (string, bool) {
	for _, k := range keys {
		raw, ok := m[k]
		if !ok || raw == nil {
			continue
		}
		switch v := raw.(type) {
		case string:
			return strings.TrimSpace(v), true
		case []any:
			if len(v) > 0 && v[0] != nil {
				return strings.TrimSpace(fmt.Sprint(v[0])), true
			}
		case []string:
			if len(v) > 0 {
				return strings.TrimSpace(v[0]), true
			}
		default:
			return strings.TrimSpace(fmt.Sprint(v)), true
		}
	}
	return "", false
}

func parseFloatAny(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	default:
		return 0, false
	}
}
