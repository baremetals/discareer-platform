package httpadapter_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	cmsadapter "discareer.co.uk/assessment-service/internal/adapters/cms"
	httpadapter "discareer.co.uk/assessment-service/internal/adapters/http"
	"discareer.co.uk/assessment-service/internal/adapters/memory"
	"discareer.co.uk/assessment-service/internal/application"
	"discareer.co.uk/assessment-service/internal/domain"
	"discareer.co.uk/testkit"
)

func setupHTTPTestHarness(t *testing.T) (*http.ServeMux, *memory.Repo, *memory.UserDirectory, *memory.EventPublisher) {
	t.Helper()
	repo := memory.NewRepo()
	// Use deterministic 2-question, 2-career-path subset for crisp golden contract assertions when needed,
	// or full fallback catalog. Let's use the full fallback catalog (12 questions, 5 career paths) for full parity!
	content := memory.NewContentProvider(cmsadapter.FallbackAssessmentQuestions(), cmsadapter.FallbackCareerPaths())
	users := memory.NewUserDirectory()
	users.Put(domain.UserRef{
		ID:         42,
		FirebaseID: "fb_42",
		Email:      "ada@discareer.co.uk",
		FirstName:  "Ada",
	})
	pub := memory.NewEventPublisher()
	svc := application.NewAssessmentService(repo, content, users, pub).
		WithClock(func() time.Time { return time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC) }).
		WithIDGenerator(func() string { return "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee" })

	mux := http.NewServeMux()
	httpadapter.NewAssessmentHandler(svc).RegisterRoutes(mux)
	return mux, repo, users, pub
}

func TestAssessmentHandler_GetQuestionsPublicAndGoldenContract(t *testing.T) {
	mux, _, _, _ := setupHTTPTestHarness(t)

	req := httptest.NewRequest(http.MethodGet, "/api/assessment/questions", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	testkit.AssertJSONContract(t, rec.Body.Bytes(), "testdata/questions.golden.json")
}

func TestAssessmentHandler_ProtectedRoutesRequireAuthAndMap404(t *testing.T) {
	mux, _, _, _ := setupHTTPTestHarness(t)

	routes := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/assessment/submit", `{"responses":[{"questionId":"q1_outage_triage","selectedOptionKey":"opt_1a"}]}`},
		{http.MethodGet, "/api/assessment/latest-assessment", ""},
		{http.MethodGet, "/api/users/me/career-paths", ""},
		{http.MethodGet, "/api/users/me/all-career-paths", ""},
	}

	for _, rt := range routes {
		t.Run("401 missing header "+rt.method+" "+rt.path, func(t *testing.T) {
			req := httptest.NewRequest(rt.method, rt.path, strings.NewReader(rt.body))
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("expected 401, got %d: %s", rec.Code, rec.Body.String())
			}
		})

		t.Run("404 unknown firebase user "+rt.method+" "+rt.path, func(t *testing.T) {
			req := httptest.NewRequest(rt.method, rt.path, strings.NewReader(rt.body))
			req.Header.Set("X-User-Firebase-UID", "fb_does_not_exist")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestAssessmentHandler_SubmitValidationIDORErrorMappingAndGoldenContract(t *testing.T) {
	mux, repo, users, _ := setupHTTPTestHarness(t)

	t.Run("happy path with integer questionId, selectedOptionKey mirror, spoofed userId ignored, golden contract", func(t *testing.T) {
		body := `{
			"userId": "spoofed-victim-uid",
			"selectedInterests": ["Finance"],
			"selectedCareerPaths": ["accountancy"],
			"responses": [
				{"questionId": 1, "selectedOptionKey": "opt_1a", "deepFocus": 9999},
				{"questionId": "q4_blank_slate", "selectedResponseText": "Cautious about the lack of clarity—I do my best work when there are clear requirements, standards, and established success metrics first."}
			]
		}`
		req := httptest.NewRequest(http.MethodPost, "/api/assessment/submit", strings.NewReader(body))
		req.Header.Set("X-User-Firebase-UID", "fb_42")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "spoofed-victim-uid") {
			t.Fatalf("IDOR leak: spoofed userId appeared in response")
		}
		testkit.AssertJSONContract(
			t,
			rec.Body.Bytes(),
			"testdata/submit_assessment.golden.json",
			testkit.MaskString("data.sessionId"),
			testkit.MaskString("data.createdAt"),
			testkit.MaskString("data.updatedAt"),
		)
	})

	t.Run("400 on float questionId", func(t *testing.T) {
		body := `{"responses":[{"questionId":1.5,"selectedOptionKey":"opt_1a"}]}`
		req := httptest.NewRequest(http.MethodPost, "/api/assessment/submit", strings.NewReader(body))
		req.Header.Set("X-User-Firebase-UID", "fb_42")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 on float questionId, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("400 on bad JSON", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/assessment/submit", strings.NewReader(`{not json`))
		req.Header.Set("X-User-Firebase-UID", "fb_42")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 on bad JSON, got %d", rec.Code)
		}
	})

	t.Run("413 on body > 64 KiB", func(t *testing.T) {
		oversize := `{"responses":[{"questionId":"1","selectedResponseText":"` + strings.Repeat("a", 70000) + `"}]}`
		req := httptest.NewRequest(http.MethodPost, "/api/assessment/submit", strings.NewReader(oversize))
		req.Header.Set("X-User-Firebase-UID", "fb_42")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("expected 413 on oversize body, got %d", rec.Code)
		}
	})

	t.Run("422 on duplicate canonical questionId", func(t *testing.T) {
		body := `{"responses":[{"questionId":"q1_outage_triage","selectedOptionKey":"opt_1a"},{"questionId":1,"selectedOptionKey":"opt_1b"}]}`
		req := httptest.NewRequest(http.MethodPost, "/api/assessment/submit", strings.NewReader(body))
		req.Header.Set("X-User-Firebase-UID", "fb_42")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 on duplicate questionId, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("502 on core-api upstream error", func(t *testing.T) {
		users.ErrUpstream = domain.ErrUpstreamUnavailable
		defer func() { users.ErrUpstream = nil }()
		body := `{"responses":[{"questionId":"q1_outage_triage","selectedOptionKey":"opt_1a"}]}`
		req := httptest.NewRequest(http.MethodPost, "/api/assessment/submit", strings.NewReader(body))
		req.Header.Set("X-User-Firebase-UID", "fb_42")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("expected 502 on upstream error, got %d", rec.Code)
		}
	})

	t.Run("500 on DB failure", func(t *testing.T) {
		repo.ErrCreate = errors.New("connection refused")
		defer func() { repo.ErrCreate = nil }()
		body := `{"responses":[{"questionId":"q1_outage_triage","selectedOptionKey":"opt_1a"}]}`
		req := httptest.NewRequest(http.MethodPost, "/api/assessment/submit", strings.NewReader(body))
		req.Header.Set("X-User-Firebase-UID", "fb_42")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500 on DB error, got %d", rec.Code)
		}
	})
}

func TestAssessmentHandler_LatestAndCareerPathsAndGoldenContracts(t *testing.T) {
	t.Run("empty states return exact envelopes with non-nil arrays", func(t *testing.T) {
		mux, _, _, _ := setupHTTPTestHarness(t)

		req := httptest.NewRequest(http.MethodGet, "/api/assessment/latest-assessment", nil)
		req.Header.Set("X-User-Firebase-UID", "fb_42")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		var env map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &env)
		if env["message"] != "No assessment sessions found." || env["data"] != nil {
			t.Fatalf("unexpected empty latest-assessment response: %s", rec.Body.String())
		}

		req2 := httptest.NewRequest(http.MethodGet, "/api/users/me/career-paths", nil)
		req2.Header.Set("X-User-Firebase-UID", "fb_42")
		rec2 := httptest.NewRecorder()
		mux.ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec2.Code)
		}
		if !bytes.Contains(rec2.Body.Bytes(), []byte(`"data":[]`)) {
			t.Fatalf("expected non-nil empty [] data array, got %s", rec2.Body.String())
		}
	})

	t.Run("invalid ?send_all=maybe returns 422", func(t *testing.T) {
		mux, _, _, _ := setupHTTPTestHarness(t)
		req := httptest.NewRequest(http.MethodGet, "/api/users/me/career-paths?send_all=maybe", nil)
		req.Header.Set("X-User-Firebase-UID", "fb_42")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 for invalid send_all, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("legacy user_responses fallback golden contract uses Operation successful (Appraisal #1)", func(t *testing.T) {
		mux, repo, _, _ := setupHTTPTestHarness(t)
		repo.SeedLegacyResponses(42, []domain.LegacyUserResponse{
			{
				ID:                    101,
				QuestionID:            1,
				AssessmentSessionID:   "legacy-session-001",
				SelectedResponseText:  "Strongly Agree",
				SelectedResponseScore: 5,
				CreatedAt:             1700000000,
			},
		})

		req := httptest.NewRequest(http.MethodGet, "/api/assessment/latest-assessment", nil)
		req.Header.Set("X-User-Firebase-UID", "fb_42")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		testkit.AssertJSONContract(t, rec.Body.Bytes(), "testdata/latest_assessment_legacy_fallback.golden.json")
	})

	t.Run("legacy user_career_path_scores fallback golden contract (Appraisal #2)", func(t *testing.T) {
		mux, repo, _, _ := setupHTTPTestHarness(t)
		thresh := 3
		contrib := 12.0
		repo.SeedLegacyCareerScores(42, "legacy-cp-session-001", []domain.LegacyCareerPathScore{
			{
				ID:                    1,
				UserID:                42,
				AssessmentSessionID:   "legacy-cp-session-001",
				CareerPathID:          1,
				CalculatedScore:       82.5,
				IsRecommended:         true,
				CriticalThresholdsMet: true,
				MatchDetails: []domain.MatchDetailFactor{
					{
						AttributeName:       "Analytical Thinking",
						Status:              "CRITICAL_MET",
						UserScore:           4,
						RequiredThreshold:   &thresh,
						ContributionToScore: &contrib,
					},
				},
				CreatedAt: 1700000100,
			},
			{
				ID:                    2,
				UserID:                42,
				AssessmentSessionID:   "legacy-cp-session-001",
				CareerPathID:          99,
				CalculatedScore:       95.0,
				IsRecommended:         false,
				CriticalThresholdsMet: true,
				CreatedAt:             1700000100,
			},
		})

		req := httptest.NewRequest(http.MethodGet, "/api/users/me/career-paths", nil)
		req.Header.Set("X-User-Firebase-UID", "fb_42")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		testkit.AssertJSONContract(
			t,
			rec.Body.Bytes(),
			"testdata/user_career_paths_legacy_fallback.golden.json",
			testkit.MaskString("data.assessmentSessionId"),
			testkit.MaskNumber("data.createdAt"),
		)
	})

	t.Run("primary session latest-assessment and user career-paths golden contracts + 502/500 mapping", func(t *testing.T) {
		mux, repo, users, _ := setupHTTPTestHarness(t)
		submitBody := `{
			"selectedInterests": ["Finance"],
			"selectedCareerPaths": ["accountancy"],
			"responses": [
				{"questionId": "q1_outage_triage", "selectedOptionKey": "opt_1a"},
				{"questionId": "q4_blank_slate", "selectedOptionKey": "opt_4b"}
			]
		}`
		subReq := httptest.NewRequest(http.MethodPost, "/api/assessment/submit", strings.NewReader(submitBody))
		subReq.Header.Set("X-User-Firebase-UID", "fb_42")
		subRec := httptest.NewRecorder()
		mux.ServeHTTP(subRec, subReq)
		if subRec.Code != http.StatusCreated {
			t.Fatalf("submit failed: %d %s", subRec.Code, subRec.Body.String())
		}

		// Latest assessment golden contract
		req := httptest.NewRequest(http.MethodGet, "/api/assessment/latest-assessment", nil)
		req.Header.Set("X-User-Firebase-UID", "fb_42")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("latest-assessment failed: %d %s", rec.Code, rec.Body.String())
		}
		testkit.AssertJSONContract(
			t,
			rec.Body.Bytes(),
			"testdata/latest_assessment.golden.json",
			testkit.MaskString("data.sessionId"),
			testkit.MaskString("data.assessmentSessionId"),
			testkit.MaskString("data.createdAt"),
			testkit.MaskString("data.updatedAt"),
		)

		// User career paths golden contract
		req2 := httptest.NewRequest(http.MethodGet, "/api/users/me/career-paths", nil)
		req2.Header.Set("X-User-Firebase-UID", "fb_42")
		rec2 := httptest.NewRecorder()
		mux.ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusOK {
			t.Fatalf("career-paths failed: %d %s", rec2.Code, rec2.Body.String())
		}
		testkit.AssertJSONContract(
			t,
			rec2.Body.Bytes(),
			"testdata/user_career_paths.golden.json",
			testkit.MaskString("data.sessionId"),
			testkit.MaskString("data.assessmentSessionId"),
			testkit.MaskString("data.createdAt"),
			testkit.MaskString("data.updatedAt"),
		)

		// All career paths returns 200
		req3 := httptest.NewRequest(http.MethodGet, "/api/users/me/all-career-paths", nil)
		req3.Header.Set("X-User-Firebase-UID", "fb_42")
		rec3 := httptest.NewRecorder()
		mux.ServeHTTP(rec3, req3)
		if rec3.Code != http.StatusOK {
			t.Fatalf("all-career-paths failed: %d %s", rec3.Code, rec3.Body.String())
		}

		// 502 upstream error on GET
		users.ErrUpstream = domain.ErrUpstreamUnavailable
		req4 := httptest.NewRequest(http.MethodGet, "/api/assessment/latest-assessment", nil)
		req4.Header.Set("X-User-Firebase-UID", "fb_42")
		rec4 := httptest.NewRecorder()
		mux.ServeHTTP(rec4, req4)
		users.ErrUpstream = nil
		if rec4.Code != http.StatusBadGateway {
			t.Fatalf("expected 502 on GET upstream failure, got %d", rec4.Code)
		}

		// 500 DB error on GET
		repo.ErrGetLatestSession = errors.New("db timeout")
		req5 := httptest.NewRequest(http.MethodGet, "/api/users/me/all-career-paths", nil)
		req5.Header.Set("X-User-Firebase-UID", "fb_42")
		rec5 := httptest.NewRecorder()
		mux.ServeHTTP(rec5, req5)
		repo.ErrGetLatestSession = nil
		if rec5.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500 on GET DB failure, got %d", rec5.Code)
		}
	})
}

func TestHealthHandler_LivezReadyzAndOptionalDegradedCache(t *testing.T) {
	pgCalls := 0
	pgErr := error(nil)
	rmqErr := errors.New("rmq down")

	mux := http.NewServeMux()
	httpadapter.NewHealthHandler(
		"assessment-service",
		httpadapter.DependencyCheck{
			Name: "postgres",
			Ping: func(_ context.Context) error {
				pgCalls++
				return pgErr
			},
		},
		httpadapter.DependencyCheck{
			Name:     "rabbitmq",
			Ping:     func(_ context.Context) error { return rmqErr },
			Optional: true,
		},
	).RegisterRoutes(mux)

	// /livez -> 200
	liveRec := httptest.NewRecorder()
	mux.ServeHTTP(liveRec, httptest.NewRequest(http.MethodGet, "/livez", nil))
	if liveRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /livez, got %d", liveRec.Code)
	}

	// /readyz -> 200 degraded when only optional rabbitmq down; cached on second call
	r1 := httptest.NewRecorder()
	mux.ServeHTTP(r1, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if r1.Code != http.StatusOK || !strings.Contains(r1.Body.String(), `"status":"degraded"`) {
		t.Fatalf("expected 200 degraded, got %d %s", r1.Code, r1.Body.String())
	}
	r2 := httptest.NewRecorder()
	mux.ServeHTTP(r2, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if pgCalls != 1 {
		t.Fatalf("expected readyz TTL cache to reuse result (1 ping), got %d pings", pgCalls)
	}

	// Required postgres down -> 503 not_ready
	muxDown := http.NewServeMux()
	httpadapter.NewHealthHandler(
		"assessment-service",
		httpadapter.DependencyCheck{
			Name: "postgres",
			Ping: func(_ context.Context) error { return errors.New("pg down") },
		},
	).RegisterRoutes(muxDown)
	rDown := httptest.NewRecorder()
	muxDown.ServeHTTP(rDown, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rDown.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when postgres down, got %d %s", rDown.Code, rDown.Body.String())
	}
}
