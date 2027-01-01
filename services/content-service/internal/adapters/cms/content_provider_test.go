package cmsadapter_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"discareer.co.uk/cms"
	cmsadapter "discareer.co.uk/content-service/internal/adapters/cms"
)

func TestSanityContentProvider_ArticlesAndTags(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		q := r.URL.Query().Get("query")
		switch {
		case strings.Contains(q, `_type == "article"`) && strings.Contains(q, `"total"`):
			_, _ = w.Write([]byte(`{"result":{"data":[{"_id":"art-1","title":"UK Tech CVs","slug":"uk-tech-cvs"}],"total":12}}`))
		case strings.Contains(q, `_type == "article"`):
			_, _ = w.Write([]byte(`{"result":{"_id":"art-1","title":"UK Tech CVs","slug":"uk-tech-cvs"}}`))
		case strings.Contains(q, `_type == "tag"`):
			_, _ = w.Write([]byte(`{"result":{"data":[{"_id":"tag-1","name":"Career","description":"Tips","_createdAt":"2026-01-01T00:00:00Z","_updatedAt":"2026-01-02T00:00:00Z"}],"total":1}}`))
		default:
			_, _ = w.Write([]byte(`{"result":null}`))
		}
	}))
	defer srv.Close()

	client := cms.NewClient(cms.Config{
		ProjectID:  "proj123",
		Dataset:    "production",
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
	})
	provider := cmsadapter.NewSanityContentProvider(client)

	page, err := provider.GetArticles(context.Background(), 1, 10)
	if err != nil {
		t.Fatalf("GetArticles: %v", err)
	}
	if page.Total != 12 || page.PageCount != 2 || len(page.Data) != 1 || page.Data[0].ID != "art-1" {
		t.Fatalf("unexpected article page: %+v", page)
	}

	art, err := provider.GetArticleByID(context.Background(), "art-1")
	if err != nil || art == nil || art.ID != "art-1" {
		t.Fatalf("unexpected article by id: %+v err=%v", art, err)
	}

	tags, err := provider.GetTags(context.Background(), 1, 10)
	if err != nil || tags.Total != 1 || len(tags.Data) != 1 || tags.Data[0].Name != "Career" {
		t.Fatalf("unexpected tags: %+v err=%v", tags, err)
	}
}
