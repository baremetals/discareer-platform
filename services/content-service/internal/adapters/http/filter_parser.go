package httpadapter

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"discareer.co.uk/content-service/internal/domain"
)

// parseRequestFilters mirrors legacy FastAPI parse_filters (page, limit, sortBy, sortOrder, filters JSON, extras JSON).
func parseRequestFilters(r *http.Request) (domain.ListFilters, error) {
	q := r.URL.Query()
	out := domain.ListFilters{
		Page:      domain.DefaultPage,
		Limit:     domain.DefaultLimit,
		SortBy:    "created_at",
		SortOrder: "asc",
	}

	if rawPage := strings.TrimSpace(q.Get("page")); rawPage != "" {
		v, err := strconv.Atoi(rawPage)
		if err != nil || v < 1 {
			return out, &domain.ValidationError{Message: "page must be an integer >= 1"}
		}
		out.Page = v
	}

	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		v, err := strconv.Atoi(rawLimit)
		if err != nil || v < 1 || v > domain.MaxLimit {
			return out, &domain.ValidationError{Message: "limit must be an integer between 1 and 100"}
		}
		out.Limit = v
	}

	if sortBy := strings.TrimSpace(q.Get("sortBy")); sortBy != "" {
		out.SortBy = camelToSnake(sortBy)
	} else if sortBy := strings.TrimSpace(q.Get("sort_by")); sortBy != "" {
		out.SortBy = camelToSnake(sortBy)
	}

	if sortOrder := strings.TrimSpace(q.Get("sortOrder")); sortOrder != "" {
		order := strings.ToLower(sortOrder)
		if order != "asc" && order != "desc" {
			return out, &domain.ValidationError{Message: "sortOrder must be 'asc' or 'desc'"}
		}
		out.SortOrder = order
	} else if sortOrder := strings.TrimSpace(q.Get("sort_order")); sortOrder != "" {
		order := strings.ToLower(sortOrder)
		if order != "asc" && order != "desc" {
			return out, &domain.ValidationError{Message: "sortOrder must be 'asc' or 'desc'"}
		}
		out.SortOrder = order
	}

	if rawFilters := strings.TrimSpace(q.Get("filters")); rawFilters != "" {
		if len(rawFilters) > 4096 {
			return out, &domain.ValidationError{Message: "filters parameter too large"}
		}
		var rawMap map[string]any
		if err := json.Unmarshal([]byte(rawFilters), &rawMap); err != nil {
			return out, &domain.ValidationError{Message: "invalid filters JSON"}
		}
		out.Filters = convertKeysToSnakeCase(rawMap)
	}

	if rawExtras := strings.TrimSpace(q.Get("extras")); rawExtras != "" {
		if len(rawExtras) > 4096 {
			return out, &domain.ValidationError{Message: "extras parameter too large"}
		}
		var rawMap map[string]any
		if err := json.Unmarshal([]byte(rawExtras), &rawMap); err != nil {
			return out, &domain.ValidationError{Message: "invalid extras JSON"}
		}
		out.Extras = rawMap
	}

	return out, nil
}

func parsePageLimit(r *http.Request, defaultLimit int) (int, int, error) {
	q := r.URL.Query()
	page := domain.DefaultPage
	limit := defaultLimit

	if rawPage := strings.TrimSpace(q.Get("page")); rawPage != "" {
		v, err := strconv.Atoi(rawPage)
		if err != nil || v < 1 {
			return 0, 0, &domain.ValidationError{Message: "page must be an integer >= 1"}
		}
		page = v
	}
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		v, err := strconv.Atoi(rawLimit)
		if err != nil || v < 1 || v > domain.MaxLimit {
			return 0, 0, &domain.ValidationError{Message: "limit must be an integer between 1 and 100"}
		}
		limit = v
	}
	return page, limit, nil
}

func convertKeysToSnakeCase(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		snakeKey := camelToSnake(k)
		switch typed := v.(type) {
		case map[string]any:
			out[snakeKey] = convertKeysToSnakeCase(typed)
		default:
			out[snakeKey] = v
		}
	}
	return out
}

func camelToSnake(s string) string {
	var b strings.Builder
	runes := []rune(s)
	for i, r := range runes {
		if unicode.IsUpper(r) {
			if i > 0 && (unicode.IsLower(runes[i-1]) || unicode.IsDigit(runes[i-1]) || (i+1 < len(runes) && unicode.IsLower(runes[i+1]))) {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(r))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
