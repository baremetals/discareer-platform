package application

import (
	"context"
	"log/slog"
	"strings"

	"discareer.co.uk/content-service/internal/domain"
	"discareer.co.uk/content-service/internal/ports"
)

type ExploreService struct {
	exploreRepo  ports.ExploreRepository
	jobRoleRepo  ports.JobRoleRepository
	bookmarkRepo ports.BookmarkRepository
	cms          ports.CMSContentProvider
	users        ports.UserDirectoryClient
}

func NewExploreService(
	exploreRepo ports.ExploreRepository,
	jobRoleRepo ports.JobRoleRepository,
	bookmarkRepo ports.BookmarkRepository,
	cms ports.CMSContentProvider,
	users ports.UserDirectoryClient,
) *ExploreService {
	return &ExploreService{
		exploreRepo:  exploreRepo,
		jobRoleRepo:  jobRoleRepo,
		bookmarkRepo: bookmarkRepo,
		cms:          cms,
		users:        users,
	}
}

func (s *ExploreService) ListIndustries(ctx context.Context, filters domain.ListFilters) ([]domain.Industry, int, error) {
	f := filters.NormalizeBounds(domain.DefaultLimit)
	items, total, err := s.exploreRepo.ListIndustries(ctx, f.Page, f.Limit)
	if err != nil {
		return nil, 0, err
	}
	if items == nil {
		items = []domain.Industry{}
	}
	return items, total, nil
}

func (s *ExploreService) GetIndustry(ctx context.Context, id int64) (*domain.Industry, error) {
	if id <= 0 {
		return nil, &domain.ValidationError{Message: "industry_id must be a positive integer"}
	}
	item, err := s.exploreRepo.GetIndustryByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if item == nil {
		return nil, domain.ErrNotFound
	}
	return item, nil
}

func (s *ExploreService) ListCareerPaths(ctx context.Context, filters domain.ListFilters) ([]domain.CareerPath, int, error) {
	f := filters.NormalizeBounds(domain.DefaultLimit)
	items, total, err := s.exploreRepo.ListCareerPaths(ctx, f.Page, f.Limit)
	if err != nil {
		return nil, 0, err
	}
	if items == nil {
		items = []domain.CareerPath{}
	}
	return items, total, nil
}

func (s *ExploreService) GetCareerPath(ctx context.Context, id int64) (*domain.CareerPath, error) {
	if id <= 0 {
		return nil, &domain.ValidationError{Message: "path_id must be a positive integer"}
	}
	item, err := s.exploreRepo.GetCareerPathByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if item == nil {
		return nil, domain.ErrNotFound
	}
	return item, nil
}

func (s *ExploreService) ListInterests(ctx context.Context) ([]domain.Interest, error) {
	items, err := s.exploreRepo.ListInterests(ctx)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []domain.Interest{}
	}
	return items, nil
}

func (s *ExploreService) ListJobRoles(ctx context.Context, filters domain.ListFilters) ([]domain.JobRole, int, int, int, int, error) {
	f := filters.NormalizeBounds(domain.DefaultLimit)
	criteria, err := domain.BuildJobRoleCriteria(f)
	if err != nil {
		return nil, 0, 0, 0, 0, err
	}

	var (
		items []domain.JobRole
		total int
	)
	if criteria.UseScoreSorting {
		all, err := s.jobRoleRepo.ListAllFiltered(ctx, criteria)
		if err != nil {
			return nil, 0, 0, 0, 0, err
		}
		domain.SortJobRolesByComplexityAndSalary(all)
		total = len(all)
		offset := (f.Page - 1) * f.Limit
		if offset >= total {
			items = []domain.JobRole{}
		} else {
			end := offset + f.Limit
			if end > total {
				end = total
			}
			items = all[offset:end]
		}
	} else {
		items, total, err = s.jobRoleRepo.ListPaginatedFiltered(ctx, criteria, f.SortBy, f.SortOrder, f.Page, f.Limit)
		if err != nil {
			return nil, 0, 0, 0, 0, err
		}
	}
	if items == nil {
		items = []domain.JobRole{}
	}
	totalPages := domain.ComputePageCount(total, f.Limit)
	return items, f.Page, f.Limit, totalPages, total, nil
}

// ListArticles fetches paginated Sanity CMS articles and optionally enriches isBookmarked
// when an authenticated Firebase UID is present (matching BOTH article_document_id and item_id).
func (s *ExploreService) ListArticles(ctx context.Context, page, limit int, authenticatedFirebaseUID string) (*domain.ArticlePage, error) {
	if page < 1 {
		page = domain.DefaultPage
	}
	if limit < 1 {
		limit = domain.DefaultLimit
	}
	if limit > domain.MaxLimit {
		limit = domain.MaxLimit
	}

	articlePage, err := s.cms.GetArticles(ctx, page, limit)
	if err != nil {
		return nil, err
	}
	if articlePage == nil {
		return &domain.ArticlePage{
			Data:     []domain.Article{},
			Page:     page,
			PageSize: limit,
		}, nil
	}
	if articlePage.Data == nil {
		articlePage.Data = []domain.Article{}
	}
	articlePage.Page = page
	articlePage.PageSize = limit
	articlePage.PageCount = domain.ComputePageCount(articlePage.Total, limit)

	uid := strings.TrimSpace(authenticatedFirebaseUID)
	if uid != "" && len(articlePage.Data) > 0 && s.users != nil && s.bookmarkRepo != nil {
		userRef, err := s.users.GetUserByFirebaseID(ctx, uid)
		if err != nil {
			// Best-effort enrichment on optional-auth public articles route: degrade cleanly to isBookmarked=false.
			slog.Warn("optional article bookmark enrichment skipped: user lookup failed", "err", err)
			return articlePage, nil
		}
		keys, err := s.bookmarkRepo.GetArticleBookmarkKeys(ctx, userRef.ID)
		if err != nil {
			slog.Warn("optional article bookmark enrichment skipped: bookmark lookup failed", "err", err)
			return articlePage, nil
		}
		for i := range articlePage.Data {
			if _, ok := keys[articlePage.Data[i].ID]; ok {
				articlePage.Data[i].IsBookmarked = true
			}
		}
	}

	return articlePage, nil
}

func (s *ExploreService) GetArticle(ctx context.Context, articleID string) (*domain.Article, error) {
	id := strings.TrimSpace(articleID)
	if id == "" || len([]rune(id)) > 200 || strings.Contains(id, "..") || strings.Contains(id, "/") {
		return nil, &domain.ValidationError{Message: "invalid article_id"}
	}
	art, err := s.cms.GetArticleByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if art == nil {
		return nil, domain.ErrNotFound
	}
	return art, nil
}

func (s *ExploreService) ListTags(ctx context.Context, page, limit int) (*domain.TagPage, error) {
	if page < 1 {
		page = domain.DefaultPage
	}
	if limit < 1 {
		limit = domain.DefaultLimit
	}
	if limit > domain.MaxLimit {
		limit = domain.MaxLimit
	}
	tagPage, err := s.cms.GetTags(ctx, page, limit)
	if err != nil {
		return nil, err
	}
	if tagPage == nil {
		return &domain.TagPage{Data: []domain.Tag{}}, nil
	}
	if tagPage.Data == nil {
		tagPage.Data = []domain.Tag{}
	}
	return tagPage, nil
}
