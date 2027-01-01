package domain

import (
	"fmt"
	"strings"
)

const (
	BookmarkTypeArticle        = "article"
	BookmarkTypeRecommendation = "recommendation"
	BookmarkTypeJobRole        = "job_role"
	BookmarkTypeVideo          = "video"
)

// ValidateBookmarkType verifies allowed consumer bookmark types.
func ValidateBookmarkType(itemType string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(itemType))
	switch normalized {
	case BookmarkTypeArticle, BookmarkTypeRecommendation, BookmarkTypeJobRole, BookmarkTypeVideo:
		return normalized, nil
	default:
		return "", &ValidationError{Message: fmt.Sprintf("invalid itemType %q", itemType)}
	}
}

// Bookmark represents a row in the bookmarks table.
type Bookmark struct {
	ID                int64
	UserID            int64
	ItemID            int64
	ItemType          string
	ArticleDocumentID *string
	CreatedAt         int64
	UpdatedAt         *int64
}

// CreateBookmarkInput holds validated parameters for creating a bookmark.
type CreateBookmarkInput struct {
	ItemID            int64
	ItemType          string
	ArticleDocumentID *string
}

// RecommendationSummary is the minimal read-only projection needed to enrich recommendation bookmarks.
type RecommendationSummary struct {
	ID               int64
	UserID           int64
	Title            string
	Description      string
	ImageURL         *string
	SiteName         string
	EndorsementCount int
}

// EnrichedBookmark pairs a Bookmark with its hydrated details map (exposed as both details & content).
type EnrichedBookmark struct {
	Bookmark Bookmark
	Details  map[string]any
}

// PaginatedBookmarks holds paginated enriched bookmarks.
type PaginatedBookmarks struct {
	Items      []EnrichedBookmark
	Page       int
	Limit      int
	TotalPages int
	TotalItems int
}
