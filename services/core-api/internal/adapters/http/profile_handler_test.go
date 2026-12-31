package httpadapter_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"discareer.co.uk/core-api/internal/adapters/entitlement"
	httpadapter "discareer.co.uk/core-api/internal/adapters/http"
	"discareer.co.uk/core-api/internal/adapters/memory"
	"discareer.co.uk/core-api/internal/application"
	"discareer.co.uk/core-api/internal/domain"
	"discareer.co.uk/testkit"
)

func newTestProfileMux(users *memory.UserRepo, storage *memory.FakeFileStorage, ai *memory.FakeCVAI) (*http.ServeMux, *memory.ProfileRepo) {
	if users == nil {
		users = memory.NewUserRepo()
	}
	profiles := memory.NewProfileRepo(users)
	if storage == nil {
		storage = &memory.FakeFileStorage{}
	}
	if ai == nil {
		ai = &memory.FakeCVAI{
			RewriteOut: "<p>Rewritten CV bullet</p>",
			ParsedResult: &domain.CVParsedResult{
				FullName: func() *string { s := "Ada Lovelace"; return &s }(),
				Email:    func() *string { s := "ada@discareer.co.uk"; return &s }(),
				Skills:   []string{"Go"},
			},
		}
	}
	svc := application.NewProfileService(users, profiles, profiles, storage, ai, entitlement.NewTierConfigChecker(profiles))
	mux := http.NewServeMux()
	httpadapter.NewProfileHandler(svc).RegisterRoutes(mux)
	httpadapter.NewAutofillHandler(svc).RegisterRoutes(mux)
	return mux, profiles
}

func TestProfileHandler_GoldenContracts(t *testing.T) {
	mux, _ := newTestProfileMux(nil, nil, nil)

	t.Run("GET /api/profile/master", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/profile/master", nil)
		req.Header.Set("X-User-Firebase-UID", "fb_uid_1")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("got %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}
		testkit.AssertJSONContract(t, rec.Body.Bytes(), "testdata/master_profile.golden.json")
	})

	t.Run("GET /api/profile/versions", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/profile/versions", nil)
		req.Header.Set("X-User-Firebase-UID", "fb_uid_1")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("got %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}
		testkit.AssertJSONContract(t, rec.Body.Bytes(), "testdata/cv_versions.golden.json")
	})

	t.Run("GET /api/users/me/autofill-profile", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/users/me/autofill-profile", nil)
		req.Header.Set("X-User-Firebase-UID", "fb_uid_1")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("got %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}
		testkit.AssertJSONContract(t, rec.Body.Bytes(), "testdata/autofill_profile.golden.json")
	})
}

func TestProfileHandler_SecurityEntitlementsAndErrorMapping(t *testing.T) {
	users := memory.NewUserRepo()
	users.Seed(domain.User{
		ID:                 2,
		FirebaseID:         "fb_free_2",
		Email:              "free2@discareer.co.uk",
		FirstName:          "Free",
		LastName:           "Two",
		Status:             domain.UserStatusActive,
		SubscriptionStatus: "free",
	})
	mux, _ := newTestProfileMux(users, nil, nil)

	t.Run("401 missing X-User-Firebase-UID", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/profile/master", nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("got %d, want 401", rec.Code)
		}
	})

	t.Run("403 + X-Upgrade-Required header on free cv_ai_rewrite", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/profile/versions/section/rewrite", bytes.NewBufferString(`{"fullCvContext":"ctx","targetText":"old"}`))
		req.Header.Set("X-User-Firebase-UID", "fb_free_2")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("got %d, want 403 (body=%s)", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("X-Upgrade-Required"); got != "true" {
			t.Fatalf("expected X-Upgrade-Required: true, got %q", got)
		}
	})

	t.Run("403 cross-user Firebase Storage IDOR on parse-cv-file", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/profile/parse-cv-file", bytes.NewBufferString(`{"path":"users/fb_victim/cvs/secret.pdf","contentType":"application/pdf"}`))
		req.Header.Set("X-User-Firebase-UID", "fb_uid_1")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("got %d, want 403 (body=%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("404 IDOR when accessing another user's CV version", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/profile/versions/501", nil)
		req.Header.Set("X-User-Firebase-UID", "fb_free_2")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("got %d, want 404 (body=%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("PUT /api/profile/master accepts legacy EducationHistory achievements alias and returns 202 with description", func(t *testing.T) {
		body := `{
			"email": "daniel@discareer.co.uk",
			"fullName": "Daniel Asante",
			"professionalSummary": "Updated summary",
			"workExperiences": [{"id":1,"companyName":"discareer","jobTitle":"Staff Eng","isCurrentRole":true}],
			"educationHistory": [{"institutionName":"UCL","degree":"MSc","achievements":"Distinction thesis"}]
		}`
		req := httptest.NewRequest(http.MethodPut, "/api/profile/master", bytes.NewBufferString(body))
		req.Header.Set("X-User-Firebase-UID", "fb_uid_1")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("got %d, want 202 (body=%s)", rec.Code, rec.Body.String())
		}
		var env struct {
			Data struct {
				EducationHistory []struct {
					Description string `json:"description"`
				} `json:"educationHistory"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(env.Data.EducationHistory) != 1 || env.Data.EducationHistory[0].Description != "Distinction thesis" {
			t.Fatalf("expected legacy achievements alias mapped to description, got %+v", env.Data.EducationHistory)
		}
	})

	t.Run("AI error mapping: 429 rate limit, 503 circuit open, 502 upstream error", func(t *testing.T) {
		longCV := strings.Repeat("Senior Go Engineer at discareer building microservices. ", 4)
		for _, tc := range []struct {
			aiErr      error
			wantStatus int
		}{
			{aiErr: domain.ErrAIRateLimited, wantStatus: http.StatusTooManyRequests},
			{aiErr: domain.ErrAIUnavailable, wantStatus: http.StatusServiceUnavailable},
			{aiErr: domain.ErrUpstreamAI, wantStatus: http.StatusBadGateway},
		} {
			aiMux, _ := newTestProfileMux(nil, nil, &memory.FakeCVAI{Err: tc.aiErr})
			req := httptest.NewRequest(http.MethodPost, "/api/profile/parse-cv", bytes.NewBufferString(`{"cvText":"`+longCV+`"}`))
			req.Header.Set("X-User-Firebase-UID", "fb_uid_1")
			rec := httptest.NewRecorder()
			aiMux.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("aiErr=%v: got %d, want %d (body=%s)", tc.aiErr, rec.Code, tc.wantStatus, rec.Body.String())
			}
		}
	})
}

func TestProfileHandler_URLValidationAndClearOnCVVersionUpdate(t *testing.T) {
	mux, _ := newTestProfileMux(nil, nil, nil)

	// 1. Stored XSS javascript: URL rejected with 400
	badReq := httptest.NewRequest(http.MethodPut, "/api/profile/versions/501", bytes.NewBufferString(`{"linkedinUrl":"javascript:alert(1)"}`))
	badReq.Header.Set("X-User-Firebase-UID", "fb_uid_1")
	badRec := httptest.NewRecorder()
	mux.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for javascript: linkedinUrl, got %d (body=%s)", badRec.Code, badRec.Body.String())
	}

	// 2. Set valid https linkedinUrl, then explicitly clear with ""
	setReq := httptest.NewRequest(http.MethodPut, "/api/profile/versions/501", bytes.NewBufferString(`{"linkedinUrl":"https://linkedin.com/in/daniel"}`))
	setReq.Header.Set("X-User-Firebase-UID", "fb_uid_1")
	setRec := httptest.NewRecorder()
	mux.ServeHTTP(setRec, setReq)
	if setRec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 setting linkedinUrl, got %d", setRec.Code)
	}

	clearReq := httptest.NewRequest(http.MethodPut, "/api/profile/versions/501", bytes.NewBufferString(`{"linkedinUrl":""}`))
	clearReq.Header.Set("X-User-Firebase-UID", "fb_uid_1")
	clearRec := httptest.NewRecorder()
	mux.ServeHTTP(clearRec, clearReq)
	if clearRec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 clearing linkedinUrl, got %d", clearRec.Code)
	}
	var env struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(clearRec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, stillPresent := env.Data["linkedinUrl"]; stillPresent {
		t.Fatalf("expected linkedinUrl cleared/omitted after empty string update, got %v", env.Data["linkedinUrl"])
	}
}

type failingEntitlementChecker struct {
	err error
}

func (f failingEntitlementChecker) Check(_ context.Context, _ *domain.User, _ string) error {
	return f.err
}

func TestProfileHandler_UpstreamBillingFailureReturns502(t *testing.T) {
	users := memory.NewUserRepo()
	profiles := memory.NewProfileRepo(users)
	svc := application.NewProfileService(
		users,
		profiles,
		profiles,
		&memory.FakeFileStorage{},
		&memory.FakeCVAI{},
		failingEntitlementChecker{err: domain.ErrUpstreamBilling},
	)
	mux := http.NewServeMux()
	httpadapter.NewProfileHandler(svc).RegisterRoutes(mux)

	req := httptest.NewRequest(http.MethodPost, "/api/profile/versions/section/rewrite", bytes.NewBufferString(`{"fullCvContext":"Go engineer","targetText":"Built APIs"}`))
	req.Header.Set("X-User-Firebase-UID", "fb_uid_1")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("got status %d, want 502 (body=%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "billing service unavailable") {
		t.Fatalf("expected client-safe 'billing service unavailable' body, got %s", rec.Body.String())
	}
}
