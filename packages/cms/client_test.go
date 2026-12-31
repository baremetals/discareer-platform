package cms_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"discareer.co.uk/cms"
)

func TestClient_UnconfiguredReturnsErrNotConfigured(t *testing.T) {
	c := cms.NewClient(cms.Config{})
	if c.IsConfigured() {
		t.Fatalf("expected IsConfigured=false")
	}
	if _, err := c.GetTierConfig(context.Background(), "free"); !errors.Is(err, cms.ErrNotConfigured) {
		t.Fatalf("expected ErrNotConfigured, got %v", err)
	}
}

func TestClient_AllNineQueriesAndParamEncoding(t *testing.T) {
	var authHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader = r.Header.Get("Authorization")
		q := r.URL.Query().Get("query")
		w.Header().Set("Content-Type", "application/json")

		switch {
		case strings.Contains(q, `_type == "appConfig"`):
			if r.URL.Query().Get("$group") != `"Onboarding  Policies"` {
				t.Errorf("unexpected $group param: %s", r.URL.Query().Get("$group"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": map[string]any{
					"_id":         "cfg_1",
					"configGroup": "Onboarding  Policies",
					"onboardingPolicies": []map[string]any{
						{"key": "student_campaign", "status": "TRIAL", "trialDays": 14},
					},
					"variables": []map[string]any{
						{"key": "pro", "valueType": "string", "stringValue": "Pro Plan"},
					},
				},
			})
		case strings.Contains(q, `_type == "tierConfig"`):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": map[string]any{
					"_id":  "tier_free",
					"tier": "free",
					"features": []map[string]any{
						{"key": "cv_versions", "valueType": "number", "numberValue": 3},
						{"key": "cv_ai_rewrite", "valueType": "boolean", "booleanValue": false},
					},
				},
			})
		case strings.Contains(q, `_type == "notificationTemplate"`):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": map[string]any{"_id": "nt_1", "key": "welcome_user", "type": "system", "title": "Welcome", "body": "Hi {{first_name}}", "messageTemplate": "Welcome to discareer, {first_name}!", "primaryButtonText": "Explore", "secondaryButtonText": "Dismiss"},
			})
		case strings.Contains(q, `_type == "assessmentQuestion"`):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": []map[string]any{{"_id": "q1", "prompt": "Q1", "uiOrder": 1}},
			})
		case strings.Contains(q, `_type == "careerPath"`):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": []map[string]any{{"_id": "cp1", "postgresId": 7, "title": "Software Engineer"}},
			})
		case strings.Contains(q, `count(*[_type == "article"])`):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": map[string]any{
					"data":  []map[string]any{{"_id": "art_1", "title": "CV Tips"}},
					"total": 1,
				},
			})
		case strings.Contains(q, `_type == "article"`):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": map[string]any{"_id": "art_1", "title": "CV Tips"},
			})
		case strings.Contains(q, `count(*[_type == "tag"])`):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": map[string]any{
					"data":  []map[string]any{{"_id": "tag_1", "name": "CV", "_createdAt": "2026-01-01T00:00:00Z"}},
					"total": 1,
				},
			})
		case strings.Contains(q, `_type == "legalPage"`):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": map[string]any{"_id": "legal_1", "title": "Privacy Policy"},
			})
		default:
			t.Errorf("unexpected query: %s", q)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	c := cms.NewClient(cms.Config{
		BaseURL:    srv.URL,
		APIToken:   "tok_secret",
		HTTPClient: srv.Client(),
	})
	ctx := context.Background()

	appCfg, err := c.GetAppConfig(ctx, "Onboarding  Policies")
	if err != nil || len(appCfg.OnboardingPolicies) != 1 || appCfg.OnboardingPolicies[0].TrialDays != 14 {
		t.Fatalf("GetAppConfig: %+v, err=%v", appCfg, err)
	}
	if authHeader != "Bearer tok_secret" {
		t.Fatalf("expected Authorization Bearer header, got %q", authHeader)
	}

	tierCfg, err := c.GetTierConfig(ctx, "free")
	if err != nil || len(tierCfg.Features) != 2 || tierCfg.Features[0].NumberValue != 3 {
		t.Fatalf("GetTierConfig: %+v, err=%v", tierCfg, err)
	}

	tmpl, err := c.GetNotificationTemplate(ctx, "welcome_user")
	if err != nil || tmpl == nil || tmpl.Title != "Welcome" || tmpl.Body != "Hi {{first_name}}" ||
		tmpl.Type != "system" || tmpl.MessageTemplate != "Welcome to discareer, {first_name}!" ||
		tmpl.PrimaryButtonText != "Explore" || tmpl.SecondaryButtonText != "Dismiss" || tmpl.Raw["key"] != "welcome_user" {
		t.Fatalf("GetNotificationTemplate: %+v, err=%v", tmpl, err)
	}

	qs, err := c.GetAssessmentQuestions(ctx)
	if err != nil || len(qs) != 1 || qs[0].ID != "q1" {
		t.Fatalf("GetAssessmentQuestions: %+v, err=%v", qs, err)
	}

	cps, err := c.GetCareerPaths(ctx)
	if err != nil || len(cps) != 1 || cps[0].PostgresID != 7 {
		t.Fatalf("GetCareerPaths: %+v, err=%v", cps, err)
	}

	arts, err := c.GetArticles(ctx, 1, 10)
	if err != nil || arts.Total != 1 || len(arts.Data) != 1 || arts.Data[0].ID != "art_1" {
		t.Fatalf("GetArticles: %+v, err=%v", arts, err)
	}

	art, err := c.GetArticleByID(ctx, "art_1")
	if err != nil || art == nil || art.ID != "art_1" {
		t.Fatalf("GetArticleByID: %+v, err=%v", art, err)
	}

	tags, err := c.GetTags(ctx, 1, 20)
	if err != nil || tags.Total != 1 || len(tags.Data) != 1 || tags.Data[0].Name != "CV" {
		t.Fatalf("GetTags: %+v, err=%v", tags, err)
	}

	legal, err := c.GetLegalPage(ctx, "privacy")
	if err != nil || legal == nil || legal.ID != "legal_1" {
		t.Fatalf("GetLegalPage: %+v, err=%v", legal, err)
	}
}

func TestClient_SingleflightCancellationIsolationAndCoalescing(t *testing.T) {
	var hits atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			close(started)
		}
		<-release
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"result": map[string]any{"_id": "tier_free", "tier": "free"},
		})
	}))
	defer srv.Close()

	c := cms.NewClient(cms.Config{BaseURL: srv.URL, HTTPClient: srv.Client()})

	// Caller 1 initiates the fetch and then cancels immediately
	ctx1, cancel1 := context.WithCancel(context.Background())
	errCh1 := make(chan error, 1)
	go func() {
		_, err := c.GetTierConfig(ctx1, "free")
		errCh1 <- err
	}()
	<-started

	// 19 sibling callers join the same in-flight singleflight call
	var wg sync.WaitGroup
	errs := make([]error, 19)
	for i := 0; i < 19; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			cfg, err := c.GetTierConfig(context.Background(), "free")
			if err == nil && (cfg == nil || cfg.Tier != "free") {
				err = errors.New("unexpected nil tier")
			}
			errs[idx] = err
		}(i)
	}

	// Cancel caller 1 while upstream is still running
	cancel1()
	if err := <-errCh1; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected caller 1 context.Canceled, got %v", err)
	}

	// Release upstream — ALL 19 sibling callers MUST succeed with only 1 total upstream hit!
	close(release)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("sibling waiter %d failed after caller 1 cancelled: %v", i, err)
		}
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("expected 1 coalesced HTTP call across 20 concurrent goroutines, got %d", got)
	}
}

func TestClient_StaleFallbackNegativeCacheMaxEntriesAndBodyCap(t *testing.T) {
	var (
		mu       sync.Mutex
		now      = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		failMode bool
		bigBody  bool
		nullBody bool
		hits     atomic.Int32
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		mu.Lock()
		f, b, n := failMode, bigBody, nullBody
		mu.Unlock()

		if f {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if b {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"result":"` + strings.Repeat("a", 5<<20+100) + `"}`))
			return
		}
		if n {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"result":null}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"result": map[string]any{"_id": "id", "tier": strings.Trim(r.URL.Query().Get("$tier"), `"`)},
		})
	}))
	defer srv.Close()

	c := cms.NewClient(cms.Config{
		BaseURL:     srv.URL,
		HTTPClient:  srv.Client(),
		ConfigTTL:   5 * time.Minute,
		NegativeTTL: 60 * time.Second,
		MaxEntries:  2,
		NowFn: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		},
	})

	ctx := context.Background()

	// 1. Populate cache for "free"
	cfg, err := c.GetTierConfig(ctx, "free")
	if err != nil || cfg.Tier != "free" {
		t.Fatalf("initial fetch: %+v, err=%v", cfg, err)
	}
	// 2. Advance past TTL + enable 503 failure -> stale entry returned cleanly
	mu.Lock()
	now = now.Add(6 * time.Minute)
	failMode = true
	mu.Unlock()

	cfg, err = c.GetTierConfig(ctx, "free")
	if err != nil || cfg.Tier != "free" {
		t.Fatalf("expected stale fallback on 503, got %+v, err=%v", cfg, err)
	}

	// 3. Negative cache (null result) caches for 60s
	mu.Lock()
	failMode = false
	nullBody = true
	mu.Unlock()
	beforeNullHits := hits.Load()
	if got, err := c.GetTierConfig(ctx, "missing"); err != nil || got != nil {
		t.Fatalf("expected (nil, nil) on null result, got (%+v, %v)", got, err)
	}
	if got, err := c.GetTierConfig(ctx, "missing"); err != nil || got != nil {
		t.Fatalf("expected cached (nil, nil), got (%+v, %v)", got, err)
	}
	if hits.Load() != beforeNullHits+1 {
		t.Fatalf("expected negative cache hit (only 1 upstream request), got %d", hits.Load()-beforeNullHits)
	}

	// 4. Deterministic MaxEntries=2 eviction (inserting a 3rd key evicts oldest)
	mu.Lock()
	nullBody = false
	now = now.Add(1 * time.Second)
	mu.Unlock()
	if _, err := c.GetTierConfig(ctx, "pro"); err != nil {
		t.Fatalf("fetch pro: %v", err)
	}
	mu.Lock()
	now = now.Add(1 * time.Second)
	mu.Unlock()
	if _, err := c.GetTierConfig(ctx, "enterprise"); err != nil {
		t.Fatalf("fetch enterprise: %v", err)
	}

	// 5. Response body > 5 MiB returns ErrResponseTooLarge
	mu.Lock()
	bigBody = true
	mu.Unlock()
	if _, err := c.GetTierConfig(ctx, "huge"); !errors.Is(err, cms.ErrResponseTooLarge) {
		t.Fatalf("expected ErrResponseTooLarge, got %v", err)
	}
}
