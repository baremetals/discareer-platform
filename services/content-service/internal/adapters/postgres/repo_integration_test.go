//go:build integration

package postgres

import (
	"context"
	"errors"
	"os"
	"testing"

	"discareer.co.uk/content-service/internal/domain"
	"discareer.co.uk/testkit"
)

func TestPostgresRepos_ExploreJobRolesBookmarksAndINC010(t *testing.T) {
	ctx := context.Background()
	dbURL := testkit.StartPostgres(t)

	pool, err := NewPool(ctx, dbURL)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	defer pool.Close()

	schemaBytes, err := os.ReadFile("testdata/schema.sql")
	if err != nil {
		t.Fatalf("read schema.sql: %v", err)
	}
	if _, err := pool.Exec(ctx, string(schemaBytes)); err != nil {
		t.Fatalf("apply schema.sql: %v", err)
	}

	// Seed realistic rows matching discareer-dev Shared Unix INTEGER schema
	if _, err := pool.Exec(ctx, `
		INSERT INTO industries (name, description) VALUES ('FinTech', 'Financial Technology'), ('HealthTech', 'Healthcare');
		INSERT INTO career_paths (name, description, category) VALUES ('Software Engineering', 'Build systems', 'Tech');
		INSERT INTO interests (category, subcategory) VALUES ('Technology', '["Go","Kubernetes"]'::jsonb);
		INSERT INTO job_roles (title, description, alias_titles, average_starting_salary, average_experienced_salary, education_requirements, skills, related_careers, progress_paths, complexity_level, career_path_id)
		VALUES
			('Go Backend Engineer', 'Distributed Go services', '["Backend Dev"]'::jsonb, '45000', '90000', '["BSc CS"]'::jsonb, '["Go","Postgres"]'::jsonb, '["SRE"]'::jsonb, 'Senior -> Staff', 'high', 1),
			('Junior QA Analyst', 'Manual and automated testing', '["Tester"]'::jsonb, '28000', '42000', '["Any Degree"]'::jsonb, '["Testing"]'::jsonb, '["SDET"]'::jsonb, 'QA -> SDET', 'low', 1);
		INSERT INTO recommendations (title, description, type, contributor, site_name, endorsement_count, site_url, user_id)
		VALUES ('Effective Go', 'Go docs', 'article', 'Go Team', 'go.dev', 5, 'https://go.dev/doc/effective_go', 99);
		INSERT INTO endorsements (user_id, recommendation_id) VALUES (10, 1);
	`); err != nil {
		t.Fatalf("seed rows: %v", err)
	}

	exploreRepo := NewExploreRepo(pool)
	jobRoleRepo := NewJobRoleRepo(pool)
	bookmarkRepo := NewBookmarkRepo(pool)

	// 1. Explore catalog
	inds, total, err := exploreRepo.ListIndustries(ctx, 1, 10)
	if err != nil || total != 2 || len(inds) != 2 {
		t.Fatalf("ListIndustries: total=%d len=%d err=%v", total, len(inds), err)
	}
	ind, err := exploreRepo.GetIndustryByID(ctx, inds[0].ID)
	if err != nil || ind == nil || ind.Name != "FinTech" {
		t.Fatalf("GetIndustryByID: %+v err=%v", ind, err)
	}
	cps, cpTotal, err := exploreRepo.ListCareerPaths(ctx, 1, 10)
	if err != nil || cpTotal != 1 || len(cps) != 1 {
		t.Fatalf("ListCareerPaths: total=%d len=%d err=%v", cpTotal, len(cps), err)
	}
	ints, err := exploreRepo.ListInterests(ctx)
	if err != nil || len(ints) != 1 || len(ints[0].Subcategory) != 2 {
		t.Fatalf("ListInterests: %+v err=%v", ints, err)
	}

	// 2. Job roles filtering + SQL sort whitelist
	cpID := cps[0].ID
	roles, jrTotal, err := jobRoleRepo.ListPaginatedFiltered(ctx, domain.JobRoleCriteria{
		CareerPathID:     &cpID,
		ComplexityLevels: []string{"high"},
		SearchTerm:       "Go",
	}, "average_experienced_salary", "desc", 1, 10)
	if err != nil || jrTotal != 1 || len(roles) != 1 || roles[0].CareerPath.Name != "Software Engineering" {
		t.Fatalf("ListPaginatedFiltered: total=%d roles=%+v err=%v", jrTotal, roles, err)
	}

	// 3. Bookmarks: create, duplicate 23505 -> ErrAlreadyBookmarked, dual article_document_id + item_id key lookup, delete
	docID := "sanity-doc-xyz"
	bm1, err := bookmarkRepo.Create(ctx, 10, domain.CreateBookmarkInput{
		ItemID:            500,
		ItemType:          domain.BookmarkTypeArticle,
		ArticleDocumentID: &docID,
	}, "user:10")
	if err != nil || bm1.ID <= 0 || bm1.CreatedAt <= 0 {
		t.Fatalf("Create article bookmark: %+v err=%v", bm1, err)
	}
	if _, err := bookmarkRepo.Create(ctx, 10, domain.CreateBookmarkInput{
		ItemID:            500,
		ItemType:          domain.BookmarkTypeArticle,
		ArticleDocumentID: &docID,
	}, "user:10"); !errors.Is(err, domain.ErrAlreadyBookmarked) {
		t.Fatalf("expected ErrAlreadyBookmarked on 23505, got %v", err)
	}

	keys, err := bookmarkRepo.GetArticleBookmarkKeys(ctx, 10)
	if err != nil {
		t.Fatalf("GetArticleBookmarkKeys: %v", err)
	}
	if _, ok := keys["sanity-doc-xyz"]; !ok {
		t.Fatalf("expected Sanity article_document_id in keys: %+v", keys)
	}
	if _, ok := keys["500"]; !ok {
		t.Fatalf("expected stringified item_id '500' in keys: %+v", keys)
	}

	// Recommendation summary & endorsement check
	recOK, err := bookmarkRepo.RecommendationExists(ctx, 1)
	if err != nil || !recOK {
		t.Fatalf("RecommendationExists: ok=%v err=%v", recOK, err)
	}
	endorsed, err := bookmarkRepo.GetEndorsedRecommendationIDs(ctx, 10, []int64{1})
	if err != nil || len(endorsed) != 1 {
		t.Fatalf("GetEndorsedRecommendationIDs: %+v err=%v", endorsed, err)
	}

	deleted, err := bookmarkRepo.DeleteByUserAndItem(ctx, 10, 500, domain.BookmarkTypeArticle)
	if err != nil || !deleted {
		t.Fatalf("DeleteByUserAndItem: deleted=%v err=%v", deleted, err)
	}

	// 4. INC-010 Mandatory Gate: assert 0 server-side prepared statements across the pool connection!
	var preparedCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_prepared_statements`).Scan(&preparedCount); err != nil {
		t.Fatalf("query pg_prepared_statements: %v", err)
	}
	if preparedCount != 0 {
		t.Fatalf("INC-010 VIOLATION: expected 0 pg_prepared_statements, got %d", preparedCount)
	}
}
