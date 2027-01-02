package cmsadapter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"discareer.co.uk/cms"
)

// handlerTransport adapts an http.Handler to http.RoundTripper using httptest.NewRecorder
// so tests exercise real packages/cms HTTP/GROQ/envelope decoding without opening TCP sockets.
type handlerTransport struct {
	handler http.Handler
}

func (t handlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	t.handler.ServeHTTP(rec, req)
	resp := rec.Result()
	resp.Request = req
	return resp, nil
}

func newTestCMSClient(handler http.HandlerFunc) *cms.Client {
	return cms.NewClient(cms.Config{
		BaseURL: "https://sanity.test/v2024-03-24/data/query/production",
		HTTPClient: &http.Client{
			Transport: handlerTransport{handler: handler},
		},
	})
}

func TestSanityAssessmentContentProvider_DecodeAndZeroValueGuards(t *testing.T) {
	client := newTestCMSClient(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(q, "assessmentQuestion") {
			_, _ = w.Write([]byte(`{"result":[{"_id":"q_cms_1","prompt":"CMS Prompt","category":"focus_style","uiOrder":1,"options":[{"_key":"k1","text":"Choice 1","deepFocus":2,"socialContact":-1}]}]}`))
			return
		}
		if strings.Contains(q, "careerPath") {
			_, _ = w.Write([]byte(`{"result":[
				{"_id":"doc_pg","postgresId":1,"title":"Accountancy","slug":{"current":"accountancy"},"description":"Fin","dayToDayReality":"Audits","coreCompetencies":["Tax"],"idealTraitProfile":{"deepFocus":2}},
				{"_id":"doc_zero_pg","postgresId":0,"title":"Sanity Only","slug":null,"description":"Desc","idealTraitProfile":null}
			]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	provider := NewSanityAssessmentContentProvider(client)

	qs, err := provider.GetAssessmentQuestions(context.Background())
	if err != nil {
		t.Fatalf("GetAssessmentQuestions: %v", err)
	}
	if len(qs) != 1 || qs[0].ID != "q_cms_1" || len(qs[0].Options) != 1 || qs[0].Options[0].Key != "k1" {
		t.Fatalf("unexpected decoded questions: %+v", qs)
	}

	cps, err := provider.GetCareerPaths(context.Background())
	if err != nil {
		t.Fatalf("GetCareerPaths: %v", err)
	}
	if len(cps) != 2 {
		t.Fatalf("expected 2 career paths, got %d", len(cps))
	}
	if id, ok := cps[0].EffectiveID().(int64); !ok || id != 1 || cps[0].Slug != "accountancy" {
		t.Fatalf("expected int64(1) & slug accountancy, got %+v", cps[0])
	}
	// Appraisal #5: PostgresID == 0 must NOT emit 0; must fall back to cp.ID ("doc_zero_pg"), and nil slug must not panic.
	if id, ok := cps[1].EffectiveID().(string); !ok || id != "doc_zero_pg" || cps[1].Slug != "" {
		t.Fatalf("expected string EffectiveID 'doc_zero_pg' & empty slug, got id=%#v slug=%q", cps[1].EffectiveID(), cps[1].Slug)
	}
}

func TestSanityAssessmentContentProvider_Fallbacks(t *testing.T) {
	t.Run("unconfigured client returns 12 questions and 5 career paths", func(t *testing.T) {
		provider := NewSanityAssessmentContentProvider(cms.NewClient(cms.Config{}))
		qs, err := provider.GetAssessmentQuestions(context.Background())
		if err != nil || len(qs) != 12 {
			t.Fatalf("expected 12 fallback questions, got len=%d err=%v", len(qs), err)
		}
		cps, err := provider.GetCareerPaths(context.Background())
		if err != nil || len(cps) != 5 {
			t.Fatalf("expected 5 fallback career paths, got len=%d err=%v", len(cps), err)
		}
	})

	t.Run("HTTP 500 falls back to static catalog", func(t *testing.T) {
		client := newTestCMSClient(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		})
		provider := NewSanityAssessmentContentProvider(client)
		qs, err := provider.GetAssessmentQuestions(context.Background())
		if err != nil || len(qs) != 12 {
			t.Fatalf("expected 12 fallback questions on 500, got len=%d err=%v", len(qs), err)
		}
		cps, err := provider.GetCareerPaths(context.Background())
		if err != nil || len(cps) != 5 {
			t.Fatalf("expected 5 fallback career paths on 500, got len=%d err=%v", len(cps), err)
		}
	})

	t.Run("empty Sanity result falls back to static catalog", func(t *testing.T) {
		client := newTestCMSClient(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"result":[]}`))
		})
		provider := NewSanityAssessmentContentProvider(client)
		qs, err := provider.GetAssessmentQuestions(context.Background())
		if err != nil || len(qs) != 12 {
			t.Fatalf("expected 12 fallback questions on empty array, got len=%d err=%v", len(qs), err)
		}
		cps, err := provider.GetCareerPaths(context.Background())
		if err != nil || len(cps) != 5 {
			t.Fatalf("expected 5 fallback career paths on empty array, got len=%d err=%v", len(cps), err)
		}
	})
}
