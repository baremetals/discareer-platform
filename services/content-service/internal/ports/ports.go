package ports

import (
	"context"

	"discareer.co.uk/content-service/internal/domain"
)

type ExploreRepository interface {
	ListIndustries(ctx context.Context, page, limit int) ([]domain.Industry, int, error)
	GetIndustryByID(ctx context.Context, id int64) (*domain.Industry, error)
	ListCareerPaths(ctx context.Context, page, limit int) ([]domain.CareerPath, int, error)
	GetCareerPathByID(ctx context.Context, id int64) (*domain.CareerPath, error)
	ListInterests(ctx context.Context) ([]domain.Interest, error)
}

type JobRoleRepository interface {
	ListAllFiltered(ctx context.Context, criteria domain.JobRoleCriteria) ([]domain.JobRole, error)
	ListPaginatedFiltered(ctx context.Context, criteria domain.JobRoleCriteria, sortBy, sortOrder string, page, limit int) ([]domain.JobRole, int, error)
	GetByIDs(ctx context.Context, ids []int64) ([]domain.JobRole, error)
}

type BookmarkRepository interface {
	Create(ctx context.Context, userID int64, input domain.CreateBookmarkInput, createdBy string) (*domain.Bookmark, error)
	GetByID(ctx context.Context, id int64) (*domain.Bookmark, error)
	ListByUserAndType(ctx context.Context, userID int64, itemType string, page, limit int) ([]domain.Bookmark, int, error)
	Exists(ctx context.Context, userID, itemID int64, itemType string) (bool, error)
	DeleteByID(ctx context.Context, id int64) (bool, error)
	DeleteByUserAndItem(ctx context.Context, userID, itemID int64, itemType string) (bool, error)
	// GetArticleBookmarkKeys returns BOTH non-empty article_document_id strings and stringified item_id values (Appraisal #1).
	GetArticleBookmarkKeys(ctx context.Context, userID int64) (map[string]struct{}, error)
	RecommendationExists(ctx context.Context, id int64) (bool, error)
	GetRecommendationSummariesByIDs(ctx context.Context, ids []int64) ([]domain.RecommendationSummary, error)
	GetEndorsedRecommendationIDs(ctx context.Context, userID int64, recommendationIDs []int64) (map[int64]struct{}, error)
}

type CMSContentProvider interface {
	GetArticles(ctx context.Context, page, limit int) (*domain.ArticlePage, error)
	GetArticleByID(ctx context.Context, idOrSlug string) (*domain.Article, error)
	GetTags(ctx context.Context, page, limit int) (*domain.TagPage, error)
}

type UserDirectoryClient interface {
	GetUserByFirebaseID(ctx context.Context, firebaseID string) (*domain.UserRef, error)
}
