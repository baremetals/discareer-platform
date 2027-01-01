package memory

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"discareer.co.uk/content-service/internal/domain"
)

// Store is a thread-safe in-memory fake implementing ExploreRepository, JobRoleRepository, and BookmarkRepository.
type Store struct {
	mu              sync.Mutex
	industries      []domain.Industry
	careerPaths     []domain.CareerPath
	interests       []domain.Interest
	jobRoles        []domain.JobRole
	bookmarks       map[int64]domain.Bookmark
	recommendations map[int64]domain.RecommendationSummary
	endorsements    map[int64]map[int64]struct{} // userID -> set of recoIDs
	nextBookmarkID  int64

	ExploreErr  error
	JobRoleErr  error
	BookmarkErr error
	NowFn       func() time.Time
}

func NewStore() *Store {
	return &Store{
		bookmarks:       make(map[int64]domain.Bookmark),
		recommendations: make(map[int64]domain.RecommendationSummary),
		endorsements:    make(map[int64]map[int64]struct{}),
	}
}

func (s *Store) SeedIndustry(ind domain.Industry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.industries = append(s.industries, ind)
}

func (s *Store) SeedCareerPath(cp domain.CareerPath) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.careerPaths = append(s.careerPaths, cp)
}

func (s *Store) SeedInterest(in domain.Interest) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.interests = append(s.interests, in)
}

func (s *Store) SeedJobRole(r domain.JobRole) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.jobRoles = append(s.jobRoles, r)
}

func (s *Store) SeedRecommendation(r domain.RecommendationSummary) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recommendations[r.ID] = r
}

func (s *Store) SeedEndorsement(userID, recoID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.endorsements[userID] == nil {
		s.endorsements[userID] = make(map[int64]struct{})
	}
	s.endorsements[userID][recoID] = struct{}{}
}

func (s *Store) ListIndustries(_ context.Context, page, limit int) ([]domain.Industry, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ExploreErr != nil {
		return nil, 0, s.ExploreErr
	}
	total := len(s.industries)
	start, end := paginateBounds(total, page, limit)
	out := append([]domain.Industry(nil), s.industries[start:end]...)
	return out, total, nil
}

func (s *Store) GetIndustryByID(_ context.Context, id int64) (*domain.Industry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ExploreErr != nil {
		return nil, s.ExploreErr
	}
	for _, ind := range s.industries {
		if ind.ID == id {
			cp := ind
			return &cp, nil
		}
	}
	return nil, nil
}

func (s *Store) ListCareerPaths(_ context.Context, page, limit int) ([]domain.CareerPath, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ExploreErr != nil {
		return nil, 0, s.ExploreErr
	}
	total := len(s.careerPaths)
	start, end := paginateBounds(total, page, limit)
	out := append([]domain.CareerPath(nil), s.careerPaths[start:end]...)
	return out, total, nil
}

func (s *Store) GetCareerPathByID(_ context.Context, id int64) (*domain.CareerPath, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ExploreErr != nil {
		return nil, s.ExploreErr
	}
	for _, cp := range s.careerPaths {
		if cp.ID == id {
			v := cp
			return &v, nil
		}
	}
	return nil, nil
}

func (s *Store) ListInterests(_ context.Context) ([]domain.Interest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ExploreErr != nil {
		return nil, s.ExploreErr
	}
	return append([]domain.Interest(nil), s.interests...), nil
}

func (s *Store) filterJobRolesLocked(criteria domain.JobRoleCriteria) []domain.JobRole {
	compSet := make(map[string]struct{}, len(criteria.ComplexityLevels))
	for _, c := range criteria.ComplexityLevels {
		compSet[strings.ToLower(c)] = struct{}{}
	}
	out := make([]domain.JobRole, 0, len(s.jobRoles))
	for _, r := range s.jobRoles {
		if criteria.CareerPathID != nil && r.CareerPathID != *criteria.CareerPathID {
			continue
		}
		if criteria.CareerPathName != "" && r.CareerPath.Name != criteria.CareerPathName {
			continue
		}
		if criteria.SearchTerm != "" {
			q := strings.ToLower(criteria.SearchTerm)
			if !strings.Contains(strings.ToLower(r.Title), q) && !strings.Contains(strings.ToLower(r.Description), q) {
				continue
			}
		}
		if len(compSet) > 0 {
			if _, ok := compSet[strings.ToLower(r.ComplexityLevel)]; !ok {
				continue
			}
		}
		out = append(out, r)
	}
	return out
}

func (s *Store) ListAllFiltered(_ context.Context, criteria domain.JobRoleCriteria) ([]domain.JobRole, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.JobRoleErr != nil {
		return nil, s.JobRoleErr
	}
	return s.filterJobRolesLocked(criteria), nil
}

func (s *Store) ListPaginatedFiltered(_ context.Context, criteria domain.JobRoleCriteria, _, _ string, page, limit int) ([]domain.JobRole, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.JobRoleErr != nil {
		return nil, 0, s.JobRoleErr
	}
	filtered := s.filterJobRolesLocked(criteria)
	total := len(filtered)
	start, end := paginateBounds(total, page, limit)
	return append([]domain.JobRole(nil), filtered[start:end]...), total, nil
}

func (s *Store) GetByIDs(_ context.Context, ids []int64) ([]domain.JobRole, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.JobRoleErr != nil {
		return nil, s.JobRoleErr
	}
	want := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		want[id] = struct{}{}
	}
	out := make([]domain.JobRole, 0, len(ids))
	for _, r := range s.jobRoles {
		if _, ok := want[r.ID]; ok {
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *Store) Create(_ context.Context, userID int64, input domain.CreateBookmarkInput, _ string) (*domain.Bookmark, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.BookmarkErr != nil {
		return nil, s.BookmarkErr
	}
	for _, b := range s.bookmarks {
		if b.UserID == userID && b.ItemID == input.ItemID && b.ItemType == input.ItemType {
			return nil, domain.ErrAlreadyBookmarked
		}
	}
	s.nextBookmarkID++
	nowFn := s.NowFn
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	now := nowFn().Unix()
	bm := domain.Bookmark{
		ID:                s.nextBookmarkID,
		UserID:            userID,
		ItemID:            input.ItemID,
		ItemType:          input.ItemType,
		ArticleDocumentID: input.ArticleDocumentID,
		CreatedAt:         now,
		UpdatedAt:         &now,
	}
	s.bookmarks[bm.ID] = bm
	cp := bm
	return &cp, nil
}

func (s *Store) GetByID(_ context.Context, id int64) (*domain.Bookmark, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.BookmarkErr != nil {
		return nil, s.BookmarkErr
	}
	b, ok := s.bookmarks[id]
	if !ok {
		return nil, nil
	}
	cp := b
	return &cp, nil
}

func (s *Store) ListByUserAndType(_ context.Context, userID int64, itemType string, page, limit int) ([]domain.Bookmark, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.BookmarkErr != nil {
		return nil, 0, s.BookmarkErr
	}
	all := make([]domain.Bookmark, 0)
	for _, b := range s.bookmarks {
		if b.UserID == userID && b.ItemType == itemType {
			all = append(all, b)
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].CreatedAt == all[j].CreatedAt {
			return all[i].ID > all[j].ID
		}
		return all[i].CreatedAt > all[j].CreatedAt
	})
	total := len(all)
	start, end := paginateBounds(total, page, limit)
	return append([]domain.Bookmark(nil), all[start:end]...), total, nil
}

func (s *Store) Exists(_ context.Context, userID, itemID int64, itemType string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.BookmarkErr != nil {
		return false, s.BookmarkErr
	}
	for _, b := range s.bookmarks {
		if b.UserID == userID && b.ItemID == itemID && b.ItemType == itemType {
			return true, nil
		}
	}
	return false, nil
}

func (s *Store) DeleteByID(_ context.Context, id int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.BookmarkErr != nil {
		return false, s.BookmarkErr
	}
	if _, ok := s.bookmarks[id]; !ok {
		return false, nil
	}
	delete(s.bookmarks, id)
	return true, nil
}

func (s *Store) DeleteByUserAndItem(_ context.Context, userID, itemID int64, itemType string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.BookmarkErr != nil {
		return false, s.BookmarkErr
	}
	for id, b := range s.bookmarks {
		if b.UserID == userID && b.ItemID == itemID && b.ItemType == itemType {
			delete(s.bookmarks, id)
			return true, nil
		}
	}
	return false, nil
}

func (s *Store) GetArticleBookmarkKeys(_ context.Context, userID int64) (map[string]struct{}, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.BookmarkErr != nil {
		return nil, s.BookmarkErr
	}
	keys := make(map[string]struct{})
	for _, b := range s.bookmarks {
		if b.UserID == userID && b.ItemType == domain.BookmarkTypeArticle {
			keys[strconv.FormatInt(b.ItemID, 10)] = struct{}{}
			if b.ArticleDocumentID != nil && strings.TrimSpace(*b.ArticleDocumentID) != "" {
				keys[strings.TrimSpace(*b.ArticleDocumentID)] = struct{}{}
			}
		}
	}
	return keys, nil
}

func (s *Store) RecommendationExists(_ context.Context, id int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.BookmarkErr != nil {
		return false, s.BookmarkErr
	}
	_, ok := s.recommendations[id]
	return ok, nil
}

func (s *Store) GetRecommendationSummariesByIDs(_ context.Context, ids []int64) ([]domain.RecommendationSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.BookmarkErr != nil {
		return nil, s.BookmarkErr
	}
	out := make([]domain.RecommendationSummary, 0, len(ids))
	for _, id := range ids {
		if r, ok := s.recommendations[id]; ok {
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *Store) GetEndorsedRecommendationIDs(_ context.Context, userID int64, recommendationIDs []int64) (map[int64]struct{}, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.BookmarkErr != nil {
		return nil, s.BookmarkErr
	}
	res := make(map[int64]struct{})
	userSet := s.endorsements[userID]
	for _, id := range recommendationIDs {
		if _, ok := userSet[id]; ok {
			res[id] = struct{}{}
		}
	}
	return res, nil
}

func paginateBounds(total, page, limit int) (int, int) {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 10
	}
	start := (page - 1) * limit
	if start >= total {
		return total, total
	}
	end := start + limit
	if end > total {
		end = total
	}
	return start, end
}

// CMSProvider is a thread-safe fake for ports.CMSContentProvider.
type CMSProvider struct {
	mu          sync.Mutex
	articles    []domain.Article
	articlesMap map[string]domain.Article
	tags        []domain.Tag
	Err         error
}

func NewCMSProvider() *CMSProvider {
	return &CMSProvider{
		articlesMap: make(map[string]domain.Article),
	}
}

func (c *CMSProvider) SeedArticle(a domain.Article) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.articles = append(c.articles, a)
	c.articlesMap[a.ID] = a
	if slug, ok := a.Attributes["slug"].(string); ok && slug != "" {
		c.articlesMap[slug] = a
	}
}

func (c *CMSProvider) SeedTag(t domain.Tag) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tags = append(c.tags, t)
}

func (c *CMSProvider) GetArticles(_ context.Context, page, limit int) (*domain.ArticlePage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Err != nil {
		return nil, c.Err
	}
	total := len(c.articles)
	start, end := paginateBounds(total, page, limit)
	items := make([]domain.Article, 0, end-start)
	for _, a := range c.articles[start:end] {
		items = append(items, a)
	}
	return &domain.ArticlePage{
		Data:      items,
		Page:      page,
		PageSize:  limit,
		PageCount: domain.ComputePageCount(total, limit),
		Total:     total,
	}, nil
}

func (c *CMSProvider) GetArticleByID(_ context.Context, idOrSlug string) (*domain.Article, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Err != nil {
		return nil, c.Err
	}
	a, ok := c.articlesMap[idOrSlug]
	if !ok {
		return nil, nil
	}
	cp := a
	return &cp, nil
}

func (c *CMSProvider) GetTags(_ context.Context, page, limit int) (*domain.TagPage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Err != nil {
		return nil, c.Err
	}
	total := len(c.tags)
	start, end := paginateBounds(total, page, limit)
	return &domain.TagPage{
		Data:  append([]domain.Tag(nil), c.tags[start:end]...),
		Total: total,
	}, nil
}

// UserDirectory is a thread-safe fake for ports.UserDirectoryClient.
type UserDirectory struct {
	mu    sync.Mutex
	users map[string]domain.UserRef
	Err   error
}

func NewUserDirectory() *UserDirectory {
	return &UserDirectory{users: make(map[string]domain.UserRef)}
}

func (u *UserDirectory) Seed(ref domain.UserRef) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.users[ref.FirebaseID] = ref
}

func (u *UserDirectory) GetUserByFirebaseID(_ context.Context, firebaseID string) (*domain.UserRef, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.Err != nil {
		return nil, u.Err
	}
	ref, ok := u.users[firebaseID]
	if !ok {
		return nil, domain.ErrUserNotFound
	}
	cp := ref
	return &cp, nil
}
