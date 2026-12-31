package application_test

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"discareer.co.uk/core-api/internal/adapters/entitlement"
	"discareer.co.uk/core-api/internal/adapters/memory"
	"discareer.co.uk/core-api/internal/application"
	"discareer.co.uk/core-api/internal/domain"
)

func buildDOCXBytes(t *testing.T, paragraphs ...string) []byte {
	t.Helper()
	var xmlBuf strings.Builder
	xmlBuf.WriteString(`<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	for _, p := range paragraphs {
		xmlBuf.WriteString(`<w:p><w:r><w:t>`)
		xmlBuf.WriteString(p)
		xmlBuf.WriteString(`</w:t></w:r></w:p>`)
	}
	xmlBuf.WriteString(`</w:body></w:document>`)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatalf("zip create: %v", err)
	}
	_, _ = w.Write([]byte(xmlBuf.String()))
	_ = zw.Close()
	return buf.Bytes()
}

func TestProfileService_EntitlementsAndFreeUploadLimit(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserRepo()
	users.Seed(domain.User{
		ID:                 2,
		FirebaseID:         "fb_free_user",
		Email:              "free@discareer.co.uk",
		FirstName:          "Free",
		LastName:           "User",
		Status:             domain.UserStatusActive,
		SubscriptionStatus: "free",
	})
	profiles := memory.NewProfileRepo(users)
	ai := &memory.FakeCVAI{RewriteOut: "<p>Improved summary</p>"}
	checker := entitlement.NewTierConfigChecker(profiles)
	svc := application.NewProfileService(users, profiles, profiles, &memory.FakeFileStorage{}, ai, checker)

	// 1. Free user blocked from cv_ai_rewrite & paid cv_file_upload
	if _, err := svc.RewriteCVSection(ctx, "fb_free_user", "Full CV context", "Old bullet"); !errors.Is(err, domain.ErrEntitlementDenied) {
		t.Fatalf("expected ErrEntitlementDenied for free cv_ai_rewrite, got %v", err)
	}
	if _, err := svc.CreateCVVersionFromUpload(
		ctx,
		"fb_free_user",
		"My Upload",
		"https://firebasestorage.googleapis.com/v0/b/bucket/o/users%2Ffb_free_user%2Fcvs%2Fa.pdf?alt=media",
		"users/fb_free_user/cvs/a.pdf",
	); !errors.Is(err, domain.ErrEntitlementDenied) {
		t.Fatalf("expected ErrEntitlementDenied for free paid-upload, got %v", err)
	}

	// 2. Free user allowed ONE free upload (JIT creates profile), second fails with 409 ErrFreeUploadUsed
	cv, err := svc.CreateCVVersionFromFreeUpload(
		ctx,
		"fb_free_user",
		"Free Upload 1",
		"https://firebasestorage.googleapis.com/v0/b/bucket/o/users%2Ffb_free_user%2Fcvs%2Fa.pdf?alt=media",
		"users/fb_free_user/cvs/a.pdf",
	)
	if err != nil || cv.SourceType != domain.CVSourceUpload {
		t.Fatalf("expected first free upload to succeed, got cv=%+v err=%v", cv, err)
	}
	if _, err := svc.CreateCVVersionFromFreeUpload(
		ctx,
		"fb_free_user",
		"Free Upload 2",
		"https://firebasestorage.googleapis.com/v0/b/bucket/o/users%2Ffb_free_user%2Fcvs%2Fb.pdf?alt=media",
		"users/fb_free_user/cvs/b.pdf",
	); !errors.Is(err, domain.ErrFreeUploadUsed) {
		t.Fatalf("expected ErrFreeUploadUsed on second free upload, got %v", err)
	}

	// 3. Pro user allowed rewrite & unlimited versions
	out, err := svc.RewriteCVSection(ctx, "fb_uid_1", "Full CV context", "Led backend migration")
	if err != nil || out != "<p>Improved summary</p>" {
		t.Fatalf("expected pro rewrite to succeed, got %q err=%v", out, err)
	}
}

func TestProfileService_ParseCVFile_IDORAndDOCXExtraction(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserRepo()
	profiles := memory.NewProfileRepo(users)
	storage := &memory.FakeFileStorage{
		Files: map[string][]byte{
			"users/fb_uid_1/cvs/my_cv.docx": buildDOCXBytes(t, "Ada Lovelace", "Principal Engineer with 10 years in Go and Kubernetes."),
			"users/fb_uid_1/cvs/my_cv.pdf":  []byte("%PDF-1.4 fake pdf bytes"),
		},
	}
	ai := &memory.FakeCVAI{
		ParsedResult: &domain.CVParsedResult{
			Email: strPtr("ada@discareer.co.uk"),
		},
	}
	svc := application.NewProfileService(users, profiles, profiles, storage, ai, entitlement.NewTierConfigChecker(profiles))

	// Cross-user IDOR blocked with ErrForbidden before storage is ever touched
	if _, err := svc.ParseCVFile(ctx, "fb_uid_1", "users/fb_victim/cvs/secret.pdf", domain.MIMEApplicationPDF); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden on cross-user storage path, got %v", err)
	}

	// DOCX extracts text and applies name fallback when AI omits full_name
	res, err := svc.ParseCVFile(ctx, "fb_uid_1", "users/fb_uid_1/cvs/my_cv.docx", domain.MIMEApplicationDOCX)
	if err != nil {
		t.Fatalf("ParseCVFile docx: %v", err)
	}
	if res.FullName == nil || *res.FullName != "Ada Lovelace" {
		t.Fatalf("expected fallback FullName 'Ada Lovelace', got %v", res.FullName)
	}

	// PDF passes inline bytes directly to AI processor
	if _, err := svc.ParseCVFile(ctx, "fb_uid_1", "users/fb_uid_1/cvs/my_cv.pdf", domain.MIMEApplicationPDF); err != nil {
		t.Fatalf("ParseCVFile pdf: %v", err)
	}
	if ai.LastFileMIME != domain.MIMEApplicationPDF {
		t.Fatalf("expected AI called with %q, got %q", domain.MIMEApplicationPDF, ai.LastFileMIME)
	}
}

func TestProfileService_AutofillPreferencesAndDefaultCV(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserRepo()
	profiles := memory.NewProfileRepo(users)
	svc := application.NewProfileService(users, profiles, profiles, nil, nil, entitlement.NewTierConfigChecker(profiles))

	af, err := svc.UpdateAutofillPreferences(ctx, "fb_uid_1", domain.AutofillPreferencesPatch{
		HasGitHubURL:          true,
		GitHubURL:             strPtr("https://github.com/daniel"),
		HasDefaultCVVersionID: true,
		DefaultCVVersionID:    func() *int64 { v := int64(501); return &v }(),
	})
	if err != nil {
		t.Fatalf("UpdateAutofillPreferences: %v", err)
	}
	if af.GitHubURL == nil || *af.GitHubURL != "https://github.com/daniel" || !af.HasUKRightToWork || af.RequiresSponsorship {
		t.Fatalf("unexpected autofill profile: %+v", af)
	}
	if len(af.CVVersions) != 1 || !af.CVVersions[0].IsDefault {
		t.Fatalf("expected CV 501 marked default, got %+v", af.CVVersions)
	}
}
