package httpadapter_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	httpadapter "discareer.co.uk/content-service/internal/adapters/http"
	"discareer.co.uk/content-service/internal/adapters/memory"
	"discareer.co.uk/content-service/internal/application"
	"discareer.co.uk/content-service/internal/domain"
	"discareer.co.uk/testkit"
)

func strPtr(s string) *string { return &s }

func newTestMux() (*http.ServeMux, *memory.Store, *memory.CMSProvider, *memory.UserDirectory) {
	store := memory.NewStore()
	cmsFake := memory.NewCMSProvider()
	users := memory.NewUserDirectory()

	exploreSvc := application.NewExploreService(store, store, store, cmsFake, users)
	bookmarkSvc := application.NewBookmarkService(store, store, cmsFake, users)

	mux := http.NewServeMux()
	httpadapter.NewExploreHandler(exploreSvc).RegisterRoutes(mux)
	httpadapter.NewBookmarkHandler(bookmarkSvc).RegisterRoutes(mux)
	return mux, store, cmsFake, users
}

func TestExploreHandler_GoldenContractsAndOptionalJWTAntiSpoofing(t *testing.T) {
	mux, store, cmsFake, users := newTestMux()

	users.Seed(domain.UserRef{ID: 10, FirebaseID: "fb-uid-10"})
	cmsFake.SeedArticle(domain.Article{
		ID:         "sanity-art-1",
		Attributes: map[string]any{"title": "UK Tech CVs", "slug": "uk-tech-cvs"},
	})
	cmsFake.SeedArticle(domain.Article{
		ID:         "sanity-art-2",
		Attributes: map[string]any{"title": "Second Article", "slug": "second"},
	})
	cmsFake.SeedTag(domain.Tag{
		ID:          1,
		DocumentID:  "tag-doc-1",
		Name:        "Career",
		Description: strPtr("Career growth tips"),
		CreatedAt:   "2026-01-01T00:00:00Z",
		UpdatedAt:   "2026-01-02T00:00:00Z",
		PublishedAt: "2026-01-01T00:00:00Z",
	})
	store.SeedJobRole(domain.JobRole{
		ID:                       11,
		Title:                    "Go Backend Engineer",
		Description:              "Designs distributed services in Go",
		AliasTitles:              []string{"Backend Developer"},
		AverageStartingSalary:    "45000",
		AverageExperiencedSalary: "85000",
		EducationRequirements:    []string{"BSc Computer Science"},
		Skills:                   []string{"Go", "PostgreSQL"},
		RelatedCareers:           []string{"Platform Engineer"},
		ProgressPaths:            "Senior -> Staff",
		ComplexityLevel:          "high",
		CareerPathID:             3,
		CareerPath:               domain.CareerPath{ID: 3, Name: "Software Engineering", Description: strPtr("Build scalable systems")},
	})
	if _, err := store.Create(context.Background(), 10, domain.CreateBookmarkInput{
		ItemID:            901,
		ItemType:          domain.BookmarkTypeArticle,
		ArticleDocumentID: strPtr("sanity-art-1"),
	}, "user:10"); err != nil {
		t.Fatalf("seed article bookmark: %v", err)
	}

	// 1. Spoofed X-User-Firebase-UID WITHOUT Authorization header MUST be ignored (isBookmarked=false).
	req := httptest.NewRequest(http.MethodGet, "/api/resources/explore/articles?page=1&limit=1", nil)
	req.Header.Set("X-User-Firebase-UID", "fb-uid-10")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("spoofed anon articles got %d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"isBookmarked":true`) {
		t.Fatalf("spoofed UID without Bearer header leaked bookmark status: %s", rec.Body.String())
	}

	// 2. Valid Bearer header + verified X-User-Firebase-UID -> golden contract with isBookmarked=true + meta.pagination.
	req = httptest.NewRequest(http.MethodGet, "/api/resources/explore/articles?page=1&limit=1", nil)
	req.Header.Set("Authorization", "Bearer valid-jwt")
	req.Header.Set("X-User-Firebase-UID", "fb-uid-10")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("auth articles got %d body=%s", rec.Code, rec.Body.String())
	}
	testkit.AssertJSONContract(t, rec.Body.Bytes(), "testdata/explore_articles.golden.json")

	// 3. Tags golden contract (meta.pagination.total).
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/resources/explore/tags?page=1&limit=10", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("tags got %d body=%s", rec.Code, rec.Body.String())
	}
	testkit.AssertJSONContract(t, rec.Body.Bytes(), "testdata/explore_tags.golden.json")

	// 4. Job roles golden contract.
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/resources/explore/job-roles?page=1&limit=10", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("job roles got %d body=%s", rec.Code, rec.Body.String())
	}
	testkit.AssertJSONContract(t, rec.Body.Bytes(), "testdata/explore_job_roles.golden.json")
}

func TestExploreHandler_CRUDAndErrors(t *testing.T) {
	mux, store, cmsFake, _ := newTestMux()
	store.SeedIndustry(domain.Industry{ID: 1, Name: "FinTech", Description: "Finance tech"})
	store.SeedCareerPath(domain.CareerPath{ID: 2, Name: "Cloud", Description: strPtr("Infra"), Category: strPtr("Tech")})
	store.SeedInterest(domain.Interest{ID: 3, Category: "Tech", Subcategory: []any{"Go", "K8s"}})

	// Industries list & detail & 404
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/resources/explore/industries", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "FinTech") {
		t.Fatalf("list industries got %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/resources/explore/industries/999", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing industry got %d, want 404", rec.Code)
	}

	// Career paths & interests
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/resources/explore/career-paths/2", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Cloud") {
		t.Fatalf("get career path got %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/resources/explore/interests", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "K8s") {
		t.Fatalf("list interests got %d %s", rec.Code, rec.Body.String())
	}

	// Invalid filters JSON -> 400
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/resources/explore/job-roles?filters=not-json", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid filters JSON got %d, want 400", rec.Code)
	}

	// Upstream Sanity error -> 502 (client-safe, no internal error leak)
	cmsFake.Err = fmt.Errorf("%w: secret sanity host unreachable", domain.ErrUpstreamUnavailable)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/resources/explore/tags", nil))
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "secret sanity host") {
		t.Fatalf("sanity outage got %d body=%s", rec.Code, rec.Body.String())
	}
	cmsFake.Err = nil

	// Local Postgres error -> 500
	store.ExploreErr = errors.New("db connection reset")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/resources/explore/industries", nil))
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "db connection reset") {
		t.Fatalf("db error got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestBookmarkHandler_AuthGoldenAndErrorMapping(t *testing.T) {
	mux, store, _, users := newTestMux()
	store.NowFn = func() time.Time { return time.Unix(1735689600, 0).UTC() }
	users.Seed(domain.UserRef{ID: 10, FirebaseID: "fb-uid-10"})
	users.Seed(domain.UserRef{ID: 20, FirebaseID: "fb-uid-20"})
	store.SeedJobRole(domain.JobRole{ID: 11, Title: "Go Backend Engineer", Description: "Designs distributed services in Go", ComplexityLevel: "high"})

	// 401 without X-User-Firebase-UID across bookmark endpoints
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/bookmarks/job-roles", ""},
		{http.MethodPost, "/api/bookmarks", `{"itemId":11,"itemType":"job_role"}`},
		{http.MethodDelete, "/api/bookmarks/1", ""},
		{http.MethodDelete, "/api/bookmarks/job_role/11", ""},
		{http.MethodGet, "/api/bookmarks/check/job_role/11", ""},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without UID got %d, want 401", tc.method, tc.path, rec.Code)
		}
	}

	// 413 oversized body (>16 KiB)
	huge := []byte(`{"itemId":11,"itemType":"article","articleDocumentId":"` + strings.Repeat("x", 17*1024) + `"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/bookmarks", bytes.NewReader(huge))
	req.Header.Set("X-User-Firebase-UID", "fb-uid-10")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body got %d, want 413", rec.Code)
	}

	// 201 create + 409 duplicate
	req = httptest.NewRequest(http.MethodPost, "/api/bookmarks", strings.NewReader(`{"itemId":11,"itemType":"job_role"}`))
	req.Header.Set("X-User-Firebase-UID", "fb-uid-10")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create bookmark got %d body=%s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/bookmarks", strings.NewReader(`{"itemId":11,"itemType":"job_role"}`))
	req.Header.Set("X-User-Firebase-UID", "fb-uid-10")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate bookmark got %d, want 409", rec.Code)
	}

	// Golden contract for GET /api/bookmarks/job-roles
	req = httptest.NewRequest(http.MethodGet, "/api/bookmarks/job-roles", nil)
	req.Header.Set("X-User-Firebase-UID", "fb-uid-10")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list job-role bookmarks got %d body=%s", rec.Code, rec.Body.String())
	}
	testkit.AssertJSONContract(t, rec.Body.Bytes(), "testdata/bookmarks_list.golden.json")

	// IDOR: user 20 cannot delete user 10's bookmark -> 404
	req = httptest.NewRequest(http.MethodDelete, "/api/bookmarks/1", nil)
	req.Header.Set("X-User-Firebase-UID", "fb-uid-20")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("cross-user delete got %d, want 404", rec.Code)
	}

	// Upstream core-api gRPC error -> 502
	users.Err = fmt.Errorf("%w: core-api timeout", domain.ErrUpstreamUnavailable)
	req = httptest.NewRequest(http.MethodGet, "/api/bookmarks/check/job_role/11", nil)
	req.Header.Set("X-User-Firebase-UID", "fb-uid-10")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("core-api unavailable got %d, want 502", rec.Code)
	}
}

func TestHealthHandler_ReadyAndNotReady(t *testing.T) {
	h := httpadapter.NewHealthHandler("content-service",
		httpadapter.DependencyCheck{Name: "postgres", Ping: func(context.Context) error { return nil }},
	)
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/livez", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/livez got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/readyz got %d", rec.Code)
	}

	hDown := httpadapter.NewHealthHandler("content-service",
		httpadapter.DependencyCheck{Name: "postgres", Ping: func(context.Context) error { return errors.New("db down") }},
	)
	muxDown := http.NewServeMux()
	hDown.RegisterRoutes(muxDown)
	rec = httptest.NewRecorder()
	muxDown.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("down /readyz got %d, want 503", rec.Code)
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil || payload["status"] != "not_ready" {
		t.Fatalf("unexpected /readyz payload: %s", rec.Body.String())
	}
}
