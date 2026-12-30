package httpadapter_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	httpadapter "discareer.co.uk/core-api/internal/adapters/http"
	"discareer.co.uk/core-api/internal/adapters/memory"
	"discareer.co.uk/testkit"
)

func TestUserHandler_IDORProtectionAndMe(t *testing.T) {
	mux := http.NewServeMux()
	httpadapter.NewUserHandler(memory.NewUserRepo()).RegisterRoutes(mux)

	// 1. Missing Envoy header -> 401
	req := httptest.NewRequest(http.MethodGet, "/api/users/1", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}

	// 2. Authenticated as user 2 trying to read user 1 -> 403 Forbidden (IDOR blocked!)
	req = httptest.NewRequest(http.MethodGet, "/api/users/1", nil)
	req.Header.Set("X-User-Firebase-UID", "fb_uid_2")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on IDOR attempt, got %d", rec.Code)
	}

	// 3. Authenticated as user 1 reading own profile -> 200 OK
	req = httptest.NewRequest(http.MethodGet, "/api/users/1", nil)
	req.Header.Set("X-User-Firebase-UID", "fb_uid_1")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for own profile, got %d", rec.Code)
	}

	// 4. GET /api/users/me -> 200 OK
	req = httptest.NewRequest(http.MethodGet, "/api/users/me", nil)
	req.Header.Set("X-User-Firebase-UID", "fb_uid_2")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /me, got %d", rec.Code)
	}
}

func TestUserHandler_MeGoldenContract(t *testing.T) {
	mux := http.NewServeMux()
	httpadapter.NewUserHandler(memory.NewUserRepo()).RegisterRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/users/me", nil)
	req.Header.Set("X-User-Firebase-UID", "fb_uid_1")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rec.Code)
	}

	testkit.AssertJSONContract(t, rec.Body.Bytes(), "testdata/user_me.golden.json", testkit.MaskString("servedByPod"))
}
