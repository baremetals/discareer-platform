package application

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"discareer.co.uk/content-service/internal/domain"
	"discareer.co.uk/content-service/internal/ports"
)

type BookmarkService struct {
	bookmarkRepo ports.BookmarkRepository
	jobRoleRepo  ports.JobRoleRepository
	cms          ports.CMSContentProvider
	users        ports.UserDirectoryClient
}

func NewBookmarkService(
	bookmarkRepo ports.BookmarkRepository,
	jobRoleRepo ports.JobRoleRepository,
	cms ports.CMSContentProvider,
	users ports.UserDirectoryClient,
) *BookmarkService {
	return &BookmarkService{
		bookmarkRepo: bookmarkRepo,
		jobRoleRepo:  jobRoleRepo,
		cms:          cms,
		users:        users,
	}
}

func (s *BookmarkService) resolveUser(ctx context.Context, firebaseID string) (*domain.UserRef, error) {
	uid := strings.TrimSpace(firebaseID)
	if uid == "" {
		return nil, domain.ErrUnauthorized
	}
	return s.users.GetUserByFirebaseID(ctx, uid)
}

func (s *BookmarkService) CreateBookmark(ctx context.Context, firebaseID string, input domain.CreateBookmarkInput) (*domain.Bookmark, error) {
	user, err := s.resolveUser(ctx, firebaseID)
	if err != nil {
		return nil, err
	}

	itemType, err := domain.ValidateBookmarkType(input.ItemType)
	if err != nil {
		return nil, err
	}
	if input.ItemID <= 0 {
		return nil, &domain.ValidationError{Message: "itemId must be a positive integer"}
	}
	input.ItemType = itemType
	if input.ArticleDocumentID != nil {
		trimmed := strings.TrimSpace(*input.ArticleDocumentID)
		if trimmed == "" {
			input.ArticleDocumentID = nil
		} else {
			input.ArticleDocumentID = &trimmed
		}
	}

	if err := s.validateItemExists(ctx, input.ItemID, itemType); err != nil {
		return nil, err
	}

	author := domain.TruncateAuditAuthor(fmt.Sprintf("user:%d", user.ID))
	return s.bookmarkRepo.Create(ctx, user.ID, input, author)
}

func (s *BookmarkService) validateItemExists(ctx context.Context, itemID int64, itemType string) error {
	switch itemType {
	case domain.BookmarkTypeArticle:
		// Articles live in Sanity CMS; matches legacy bookmark/service.py skipping DB check.
		return nil
	case domain.BookmarkTypeJobRole:
		roles, err := s.jobRoleRepo.GetByIDs(ctx, []int64{itemID})
		if err != nil {
			return err
		}
		if len(roles) == 0 {
			return fmt.Errorf("%w: Job role not found", domain.ErrNotFound)
		}
		return nil
	case domain.BookmarkTypeRecommendation:
		ok, err := s.bookmarkRepo.RecommendationExists(ctx, itemID)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("%w: Recommendation not found", domain.ErrNotFound)
		}
		return nil
	default:
		return &domain.ValidationError{Message: fmt.Sprintf("unsupported bookmark itemType %q", itemType)}
	}
}

func (s *BookmarkService) ListBookmarks(ctx context.Context, firebaseID, itemType string, page, limit int) (*domain.PaginatedBookmarks, error) {
	user, err := s.resolveUser(ctx, firebaseID)
	if err != nil {
		return nil, err
	}
	normalizedType, err := domain.ValidateBookmarkType(itemType)
	if err != nil {
		return nil, err
	}
	if page < 1 {
		page = domain.DefaultPage
	}
	if limit < 1 {
		limit = domain.DefaultLimit
	}
	if limit > domain.MaxLimit {
		limit = domain.MaxLimit
	}

	bookmarks, total, err := s.bookmarkRepo.ListByUserAndType(ctx, user.ID, normalizedType, page, limit)
	if err != nil {
		return nil, err
	}

	enriched := s.enrichBookmarks(ctx, bookmarks, user.ID, normalizedType)
	return &domain.PaginatedBookmarks{
		Items:      enriched,
		Page:       page,
		Limit:      limit,
		TotalPages: domain.ComputePageCount(total, limit),
		TotalItems: total,
	}, nil
}

func (s *BookmarkService) enrichBookmarks(ctx context.Context, bookmarks []domain.Bookmark, userID int64, itemType string) []domain.EnrichedBookmark {
	if len(bookmarks) == 0 {
		return []domain.EnrichedBookmark{}
	}

	detailsByItemID := make(map[int64]map[string]any, len(bookmarks))
	ids := make([]int64, 0, len(bookmarks))
	for _, b := range bookmarks {
		ids = append(ids, b.ItemID)
	}

	switch itemType {
	case domain.BookmarkTypeJobRole:
		roles, err := s.jobRoleRepo.GetByIDs(ctx, ids)
		if err != nil {
			slog.Warn("failed to enrich job_role bookmarks", "err", err)
		} else {
			for _, r := range roles {
				detailsByItemID[r.ID] = map[string]any{
					"title":       r.Title,
					"description": r.Description,
					"complexity":  r.ComplexityLevel,
				}
			}
		}

	case domain.BookmarkTypeRecommendation:
		recos, err := s.bookmarkRepo.GetRecommendationSummariesByIDs(ctx, ids)
		if err != nil {
			slog.Warn("failed to enrich recommendation bookmarks", "err", err)
		} else {
			endorsedSet, err := s.bookmarkRepo.GetEndorsedRecommendationIDs(ctx, userID, ids)
			if err != nil {
				slog.Warn("failed to fetch endorsement status for bookmarked recommendations", "err", err)
				endorsedSet = map[int64]struct{}{}
			}
			for _, r := range recos {
				_, endorsed := endorsedSet[r.ID]
				detailsByItemID[r.ID] = map[string]any{
					"title":                   r.Title,
					"description":             r.Description,
					"imageUrl":                r.ImageURL,
					"siteName":                r.SiteName,
					"endorsementCount":        r.EndorsementCount,
					"loggedInUserHasEndorsed": endorsed,
					// Owner enrichment via batch core-api GetUsersByIds arrives in PR 009B.
					"user": nil,
				}
			}
		}

	case domain.BookmarkTypeArticle:
		for _, b := range bookmarks {
			if b.ArticleDocumentID == nil || strings.TrimSpace(*b.ArticleDocumentID) == "" {
				continue
			}
			docID := strings.TrimSpace(*b.ArticleDocumentID)
			art, err := s.cms.GetArticleByID(ctx, docID)
			if err != nil {
				slog.Warn("failed to fetch sanity article for bookmark", "document_id", docID, "err", err)
				continue
			}
			if art == nil {
				continue
			}
			detailsByItemID[b.ItemID] = flattenSanityArticleForBookmark(b, art)
		}
	}

	out := make([]domain.EnrichedBookmark, 0, len(bookmarks))
	for _, b := range bookmarks {
		details := detailsByItemID[b.ItemID]
		if details == nil {
			details = map[string]any{}
		}
		out = append(out, domain.EnrichedBookmark{
			Bookmark: b,
			Details:  details,
		})
	}
	return out
}

func flattenSanityArticleForBookmark(b domain.Bookmark, art *domain.Article) map[string]any {
	attrs := art.Attributes
	if attrs == nil {
		attrs = map[string]any{}
	}
	docID := ""
	if b.ArticleDocumentID != nil {
		docID = *b.ArticleDocumentID
	}

	tags := make([]map[string]any, 0)
	if rawTags, ok := attrs["tags"].([]any); ok {
		for _, item := range rawTags {
			tmap, ok := item.(map[string]any)
			if !ok {
				continue
			}
			tid := tmap["_id"]
			if tid == nil {
				tid = tmap["id"]
			}
			tDocID := tmap["_id"]
			if tDocID == nil {
				tDocID = tmap["documentId"]
			}
			tags = append(tags, map[string]any{
				"id":          tid,
				"documentId":  tDocID,
				"name":        tmap["name"],
				"publishedAt": stringOrEmpty(tmap["publishedAt"]),
				"updatedAt":   stringOrEmpty(tmap["updatedAt"]),
				"createdAt":   stringOrEmpty(tmap["createdAt"]),
			})
		}
	}

	createdAt := stringOrEmpty(attrs["createdAt"])
	if createdAt == "" && b.CreatedAt > 0 {
		createdAt = time.Unix(b.CreatedAt, 0).UTC().Format(time.RFC3339)
	}
	slug := attrs["slug"]
	if slug == nil {
		slug = docID
	}
	featured, _ := attrs["featured"].(bool)

	return map[string]any{
		"id":          b.ID,
		"title":       stringOrEmpty(attrs["title"]),
		"description": stringOrEmpty(attrs["description"]),
		"createdAt":   createdAt,
		"updatedAt":   stringOrEmpty(attrs["updatedAt"]),
		"documentId":  docID,
		"slug":        slug,
		"body":        stringOrEmpty(attrs["body"]),
		"publishedAt": stringOrEmpty(attrs["publishedAt"]),
		"featured":    featured,
		"mediaType":   attrs["mediaType"],
		"mediaUrl":    attrs["mediaUrl"],
		"readingTime": attrs["readingTime"],
		"media":       attrs["media"],
		"seo":         attrs["seo"],
		"tags":        tags,
	}
}

func stringOrEmpty(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func (s *BookmarkService) DeleteBookmarkByID(ctx context.Context, firebaseID string, bookmarkID int64) error {
	user, err := s.resolveUser(ctx, firebaseID)
	if err != nil {
		return err
	}
	if bookmarkID <= 0 {
		return &domain.ValidationError{Message: "bookmark_id must be a positive integer"}
	}
	bm, err := s.bookmarkRepo.GetByID(ctx, bookmarkID)
	if err != nil {
		return err
	}
	// Match legacy IDOR semantics: return 404 both when missing and when owned by another user.
	if bm == nil || bm.UserID != user.ID {
		return fmt.Errorf("%w: Bookmark not found or access denied", domain.ErrNotFound)
	}
	deleted, err := s.bookmarkRepo.DeleteByID(ctx, bookmarkID)
	if err != nil {
		return err
	}
	if !deleted {
		return fmt.Errorf("%w: Bookmark not found", domain.ErrNotFound)
	}
	return nil
}

func (s *BookmarkService) DeleteBookmarkByItem(ctx context.Context, firebaseID, itemType string, itemID int64) error {
	user, err := s.resolveUser(ctx, firebaseID)
	if err != nil {
		return err
	}
	normalizedType, err := domain.ValidateBookmarkType(itemType)
	if err != nil {
		return err
	}
	if itemID <= 0 {
		return &domain.ValidationError{Message: "item_id must be a positive integer"}
	}
	deleted, err := s.bookmarkRepo.DeleteByUserAndItem(ctx, user.ID, itemID, normalizedType)
	if err != nil {
		return err
	}
	if !deleted {
		return fmt.Errorf("%w: Bookmark not found", domain.ErrNotFound)
	}
	return nil
}

func (s *BookmarkService) CheckBookmark(ctx context.Context, firebaseID, itemType string, itemID int64) (bool, error) {
	user, err := s.resolveUser(ctx, firebaseID)
	if err != nil {
		return false, err
	}
	normalizedType, err := domain.ValidateBookmarkType(itemType)
	if err != nil {
		return false, err
	}
	if itemID <= 0 {
		return false, &domain.ValidationError{Message: "item_id must be a positive integer"}
	}
	return s.bookmarkRepo.Exists(ctx, user.ID, itemID, normalizedType)
}
