package application_test

import (
	"context"
	"errors"
	"testing"

	"discareer.co.uk/content-service/internal/adapters/memory"
	"discareer.co.uk/content-service/internal/application"
	"discareer.co.uk/content-service/internal/domain"
)

func strPtr(s string) *string { return &s }

func TestExploreService_ArticlesPaginationAndDualBookmarkMatching(t *testing.T) {
	store := memory.NewStore()
	cmsFake := memory.NewCMSProvider()
	users := memory.NewUserDirectory()

	users.Seed(domain.UserRef{ID: 10, FirebaseID: "fb-uid-10"})
	cmsFake.SeedArticle(domain.Article{ID: "sanity-doc-abc", Attributes: map[string]any{"title": "CV Guide"}})
	cmsFake.SeedArticle(domain.Article{ID: "42", Attributes: map[string]any{"title": "Legacy Numeric ID"}})
	cmsFake.SeedArticle(domain.Article{ID: "sanity-doc-unbookmarked", Attributes: map[string]any{"title": "Other"}})

	// Seed bookmark matching Sanity string article_document_id AND bookmark matching numeric item_id
	if _, err := store.Create(context.Background(), 10, domain.CreateBookmarkInput{
		ItemID:            1001,
		ItemType:          domain.BookmarkTypeArticle,
		ArticleDocumentID: strPtr("sanity-doc-abc"),
	}, "user:10"); err != nil {
		t.Fatalf("seed bookmark 1: %v", err)
	}
	if _, err := store.Create(context.Background(), 10, domain.CreateBookmarkInput{
		ItemID:   42,
		ItemType: domain.BookmarkTypeArticle,
	}, "user:10"); err != nil {
		t.Fatalf("seed bookmark 2: %v", err)
	}

	svc := application.NewExploreService(store, store, store, cmsFake, users)

	// 1. Anonymous caller -> all isBookmarked=false, exact pagination metadata
	anonPage, err := svc.ListArticles(context.Background(), 1, 2, "")
	if err != nil {
		t.Fatalf("anon ListArticles: %v", err)
	}
	if anonPage.Total != 3 || anonPage.Page != 1 || anonPage.PageSize != 2 || anonPage.PageCount != 2 {
		t.Fatalf("unexpected pagination: %+v", anonPage)
	}
	if len(anonPage.Data) != 2 || anonPage.Data[0].IsBookmarked || anonPage.Data[1].IsBookmarked {
		t.Fatalf("expected anonymous articles unbookmarked: %+v", anonPage.Data)
	}

	// 2. Authenticated caller -> BOTH Sanity string _id and numeric item_id match isBookmarked=true!
	authPage, err := svc.ListArticles(context.Background(), 1, 10, "fb-uid-10")
	if err != nil {
		t.Fatalf("auth ListArticles: %v", err)
	}
	if !authPage.Data[0].IsBookmarked || !authPage.Data[1].IsBookmarked || authPage.Data[2].IsBookmarked {
		t.Fatalf("expected [true, true, false], got [%v, %v, %v]",
			authPage.Data[0].IsBookmarked, authPage.Data[1].IsBookmarked, authPage.Data[2].IsBookmarked)
	}
}

func TestBookmarkService_CRUDEnrichmentDuplicateAndIDOR(t *testing.T) {
	store := memory.NewStore()
	cmsFake := memory.NewCMSProvider()
	users := memory.NewUserDirectory()

	users.Seed(domain.UserRef{ID: 1, FirebaseID: "fb-owner"})
	users.Seed(domain.UserRef{ID: 2, FirebaseID: "fb-other"})
	store.SeedJobRole(domain.JobRole{ID: 55, Title: "Go Engineer", Description: "Build Go", ComplexityLevel: "high"})
	store.SeedRecommendation(domain.RecommendationSummary{ID: 88, UserID: 2, Title: "Go Book", SiteName: "go.dev", EndorsementCount: 3})
	store.SeedEndorsement(1, 88)
	cmsFake.SeedArticle(domain.Article{
		ID: "doc-art-1",
		Attributes: map[string]any{
			"title":       "Mastering Interviews",
			"description": "Tips",
			"slug":        "mastering-interviews",
			"featured":    true,
		},
	})

	svc := application.NewBookmarkService(store, store, cmsFake, users)

	// Missing job role -> 404
	if _, err := svc.CreateBookmark(context.Background(), "fb-owner", domain.CreateBookmarkInput{
		ItemID:   999,
		ItemType: domain.BookmarkTypeJobRole,
	}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing job role, got %v", err)
	}

	// Create job role bookmark + duplicate -> 409
	bm, err := svc.CreateBookmark(context.Background(), "fb-owner", domain.CreateBookmarkInput{
		ItemID:   55,
		ItemType: domain.BookmarkTypeJobRole,
	})
	if err != nil {
		t.Fatalf("create job_role bookmark: %v", err)
	}
	if _, err := svc.CreateBookmark(context.Background(), "fb-owner", domain.CreateBookmarkInput{
		ItemID:   55,
		ItemType: domain.BookmarkTypeJobRole,
	}); !errors.Is(err, domain.ErrAlreadyBookmarked) {
		t.Fatalf("expected ErrAlreadyBookmarked, got %v", err)
	}

	// Create article & recommendation bookmarks
	if _, err := svc.CreateBookmark(context.Background(), "fb-owner", domain.CreateBookmarkInput{
		ItemID:            7,
		ItemType:          domain.BookmarkTypeArticle,
		ArticleDocumentID: strPtr("doc-art-1"),
	}); err != nil {
		t.Fatalf("create article bookmark: %v", err)
	}
	if _, err := svc.CreateBookmark(context.Background(), "fb-owner", domain.CreateBookmarkInput{
		ItemID:   88,
		ItemType: domain.BookmarkTypeRecommendation,
	}); err != nil {
		t.Fatalf("create recommendation bookmark: %v", err)
	}

	// Check enrichment across all 3 bookmark types
	artList, err := svc.ListBookmarks(context.Background(), "fb-owner", domain.BookmarkTypeArticle, 1, 10)
	if err != nil || len(artList.Items) != 1 || artList.Items[0].Details["title"] != "Mastering Interviews" {
		t.Fatalf("unexpected article bookmark list: %+v err=%v", artList, err)
	}
	recList, err := svc.ListBookmarks(context.Background(), "fb-owner", domain.BookmarkTypeRecommendation, 1, 50)
	if err != nil || len(recList.Items) != 1 || recList.Items[0].Details["loggedInUserHasEndorsed"] != true {
		t.Fatalf("unexpected recommendation bookmark list: %+v err=%v", recList, err)
	}

	// IDOR: other user cannot delete owner's bookmark -> ErrNotFound
	if err := svc.DeleteBookmarkByID(context.Background(), "fb-other", bm.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound on cross-user delete, got %v", err)
	}

	// Owner check + delete by ID
	exists, err := svc.CheckBookmark(context.Background(), "fb-owner", domain.BookmarkTypeJobRole, 55)
	if err != nil || !exists {
		t.Fatalf("expected exists=true, got %v err=%v", exists, err)
	}
	if err := svc.DeleteBookmarkByID(context.Background(), "fb-owner", bm.ID); err != nil {
		t.Fatalf("owner delete failed: %v", err)
	}
	exists, _ = svc.CheckBookmark(context.Background(), "fb-owner", domain.BookmarkTypeJobRole, 55)
	if exists {
		t.Fatal("expected bookmark deleted")
	}
}
