package httpadapter_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	httpadapter "discareer.co.uk/core-api/internal/adapters/http"
	"discareer.co.uk/core-api/internal/adapters/memory"
	"discareer.co.uk/core-api/internal/application"
	"discareer.co.uk/core-api/internal/domain"
	"discareer.co.uk/core-api/internal/ports"
	"discareer.co.uk/events"
	"discareer.co.uk/testkit"
)

type stubIdentity struct {
	failUpdateEmail bool
	failDisable     bool
}

func (s *stubIdentity) GenerateEmailSignInLink(_ context.Context, _, _, _ string) (string, error) {
	return "", nil
}
func (s *stubIdentity) VerifyIDToken(_ context.Context, _ string) (*ports.VerifiedIdentity, error) {
	return nil, domain.ErrUnauthorized
}
func (s *stubIdentity) EnsureUser(_ context.Context, _, _ string) (string, error) { return "", nil }
func (s *stubIdentity) EnableUser(_ context.Context, _ string) error              { return nil }
func (s *stubIdentity) DisableUser(_ context.Context, _ string) error {
	if s.failDisable {
		return errors.New("firebase down")
	}
	return nil
}
func (s *stubIdentity) UpdateEmail(_ context.Context, _, _ string) error {
	if s.failUpdateEmail {
		return errors.New("email rejected by firebase")
	}
	return nil
}
func (s *stubIdentity) IssueDevIDToken(_ context.Context, _ string) (*ports.AuthTokens, error) {
	return nil, nil
}

type stubPublisher struct{}

func (stubPublisher) PublishLoginOTPRequested(_ context.Context, _ events.LoginOTPRequested) error {
	return nil
}
func (stubPublisher) PublishUserRegistered(_ context.Context, _ events.UserRegistered) error {
	return nil
}
func (stubPublisher) PublishUserDeleted(_ context.Context, _ events.UserDeleted) error {
	return nil
}
func (stubPublisher) PublishLifecycleEmailRequested(_ context.Context, _ events.LifecycleEmailRequested) error {
	return nil
}

func newTestUserMux(repo *memory.UserRepo, id *stubIdentity) *http.ServeMux {
	if id == nil {
		id = &stubIdentity{}
	}
	svc := application.NewUserService(repo, repo, id, stubPublisher{}, "")
	mux := http.NewServeMux()
	httpadapter.NewUserHandler(svc).RegisterRoutes(mux)
	return mux
}

func TestUserHandler_AuthAndRemovedLegacyByIDRoute(t *testing.T) {
	mux := newTestUserMux(memory.NewUserRepo(), nil)

	tests := []struct {
		name       string
		method     string
		path       string
		uid        string
		body       string
		wantStatus int
	}{
		{name: "GET /me missing header -> 401", method: http.MethodGet, path: "/api/users/me", wantStatus: http.StatusUnauthorized},
		{name: "PATCH /me missing header -> 401", method: http.MethodPatch, path: "/api/users/me", body: `{"firstName":"A"}`, wantStatus: http.StatusUnauthorized},
		{name: "DELETE /me missing header -> 401", method: http.MethodDelete, path: "/api/users/me", wantStatus: http.StatusUnauthorized},
		{name: "PATCH /device-settings missing header -> 401", method: http.MethodPatch, path: "/api/users/me/device-settings", body: `{"deviceId":"d1"}`, wantStatus: http.StatusUnauthorized},
		{name: "GET /completion-status missing header -> 401", method: http.MethodGet, path: "/api/users/me/details/completion-status", wantStatus: http.StatusUnauthorized},
		{name: "Phase-0 GET /api/users/1 removed -> 404", method: http.MethodGet, path: "/api/users/1", uid: "fb_uid_1", wantStatus: http.StatusNotFound},
		{name: "GET /me unknown user -> 404", method: http.MethodGet, path: "/api/users/me", uid: "fb_missing", wantStatus: http.StatusNotFound},
		{name: "PATCH /me empty patch -> 400", method: http.MethodPatch, path: "/api/users/me", uid: "fb_uid_1", body: `{}`, wantStatus: http.StatusBadRequest},
		{name: "PATCH /device-settings missing deviceId -> 400", method: http.MethodPatch, path: "/api/users/me/device-settings", uid: "fb_uid_1", body: `{"deviceType":"ios"}`, wantStatus: http.StatusBadRequest},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
			if tc.uid != "" {
				req.Header.Set("X-User-Firebase-UID", tc.uid)
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("got status %d, want %d (body=%s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}
}

func TestUserHandler_MeGoldenContract(t *testing.T) {
	mux := newTestUserMux(memory.NewUserRepo(), nil)

	req := httptest.NewRequest(http.MethodGet, "/api/users/me", nil)
	req.Header.Set("X-User-Firebase-UID", "fb_uid_1")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("got status %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	testkit.AssertJSONContract(t, rec.Body.Bytes(), "testdata/user_me.golden.json")
}

func TestUserHandler_CompletionStatusGoldenContract(t *testing.T) {
	repo := memory.NewUserRepo()
	repo.SetProfileState(1, "Experienced Go platform engineer", false)
	if err := repo.SetCompletionFlag(context.Background(), 1, domain.CompletionFlagApplications, true, 1735516800); err != nil {
		t.Fatalf("set flag: %v", err)
	}
	if err := repo.SetCompletionFlag(context.Background(), 1, domain.CompletionFlagAssessment, true, 1735516800); err != nil {
		t.Fatalf("set flag: %v", err)
	}

	mux := newTestUserMux(repo, nil)
	req := httptest.NewRequest(http.MethodGet, "/api/users/me/details/completion-status", nil)
	req.Header.Set("X-User-Firebase-UID", "fb_uid_1")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("got status %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	testkit.AssertJSONContract(t, rec.Body.Bytes(), "testdata/completion_status.golden.json")
}

func TestUserHandler_UpdateDeleteAndDeviceSettings(t *testing.T) {
	t.Run("PATCH /me returns 202 with updated CustomResponse", func(t *testing.T) {
		mux := newTestUserMux(memory.NewUserRepo(), nil)
		req := httptest.NewRequest(http.MethodPatch, "/api/users/me", bytes.NewBufferString(`{"firstName":"Dan","hasUserOnboarded":true}`))
		req.Header.Set("X-User-Firebase-UID", "fb_uid_1")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("got %d, want 202 (body=%s)", rec.Code, rec.Body.String())
		}
		var env struct {
			StatusCode int `json:"statusCode"`
			Data       struct {
				FirstName          string `json:"firstName"`
				HasUserOnboarded   bool   `json:"hasUserOnboarded"`
				SubscriptionStatus string `json:"subscriptionStatus"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if env.StatusCode != 202 || env.Data.FirstName != "Dan" || !env.Data.HasUserOnboarded || env.Data.SubscriptionStatus != "pro" {
			t.Fatalf("unexpected response: %+v", env)
		}
	})

	t.Run("PATCH /me Firebase email rejection maps to 400", func(t *testing.T) {
		mux := newTestUserMux(memory.NewUserRepo(), &stubIdentity{failUpdateEmail: true})
		req := httptest.NewRequest(http.MethodPatch, "/api/users/me", bytes.NewBufferString(`{"email":"bad@discareer.co.uk"}`))
		req.Header.Set("X-User-Firebase-UID", "fb_uid_1")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("got %d, want 400 (body=%s)", rec.Code, rec.Body.String())
		}
		if bytes.Contains(rec.Body.Bytes(), []byte("email rejected by firebase")) {
			t.Fatalf("raw upstream Firebase error leaked to HTTP client: %s", rec.Body.String())
		}
	})

	t.Run("PATCH /me/device-settings -> 204 then GET /me with x-device-id attaches device", func(t *testing.T) {
		mux := newTestUserMux(memory.NewUserRepo(), nil)
		req := httptest.NewRequest(http.MethodPatch, "/api/users/me/device-settings", bytes.NewBufferString(`{"deviceId":"iphone-16","deviceType":"ios","fcmToken":"tok123"}`))
		req.Header.Set("X-User-Firebase-UID", "fb_uid_1")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("got %d, want 204 (body=%s)", rec.Code, rec.Body.String())
		}

		meReq := httptest.NewRequest(http.MethodGet, "/api/users/me", nil)
		meReq.Header.Set("X-User-Firebase-UID", "fb_uid_1")
		meReq.Header.Set("x-device-id", "iphone-16")
		meRec := httptest.NewRecorder()
		mux.ServeHTTP(meRec, meReq)
		if meRec.Code != http.StatusOK {
			t.Fatalf("got %d, want 200", meRec.Code)
		}
		var env struct {
			Data struct {
				Device *struct {
					DeviceID string `json:"deviceId"`
				} `json:"device"`
			} `json:"data"`
		}
		if err := json.Unmarshal(meRec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if env.Data.Device == nil || env.Data.Device.DeviceID != "iphone-16" {
			t.Fatalf("expected device iphone-16, got %+v", env.Data.Device)
		}
	})

	t.Run("DELETE /me Firebase failure maps to 502 and happy path maps to 204", func(t *testing.T) {
		muxFail := newTestUserMux(memory.NewUserRepo(), &stubIdentity{failDisable: true})
		reqFail := httptest.NewRequest(http.MethodDelete, "/api/users/me", nil)
		reqFail.Header.Set("X-User-Firebase-UID", "fb_uid_1")
		recFail := httptest.NewRecorder()
		muxFail.ServeHTTP(recFail, reqFail)
		if recFail.Code != http.StatusBadGateway {
			t.Fatalf("got %d, want 502", recFail.Code)
		}

		muxOK := newTestUserMux(memory.NewUserRepo(), nil)
		reqOK := httptest.NewRequest(http.MethodDelete, "/api/users/me", nil)
		reqOK.Header.Set("X-User-Firebase-UID", "fb_uid_1")
		recOK := httptest.NewRecorder()
		muxOK.ServeHTTP(recOK, reqOK)
		if recOK.Code != http.StatusNoContent {
			t.Fatalf("got %d, want 204", recOK.Code)
		}
	})
}
