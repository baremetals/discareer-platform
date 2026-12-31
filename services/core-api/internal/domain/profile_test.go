package domain_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"strings"
	"testing"

	"discareer.co.uk/core-api/internal/domain"
)

func TestIsProfileComplete(t *testing.T) {
	name := "Ada Lovelace"
	summary := "Principal Systems Engineer"
	tests := []struct {
		name string
		p    *domain.UserProfile
		want bool
	}{
		{name: "nil profile", p: nil, want: false},
		{name: "missing summary", p: &domain.UserProfile{FullName: &name, WorkExperiences: []domain.WorkExperience{{CompanyName: "X", JobTitle: "Y"}}}, want: false},
		{name: "missing work and edu", p: &domain.UserProfile{FullName: &name, ProfessionalSummary: &summary}, want: false},
		{name: "complete with work", p: &domain.UserProfile{FullName: &name, ProfessionalSummary: &summary, WorkExperiences: []domain.WorkExperience{{CompanyName: "X", JobTitle: "Y"}}}, want: true},
		{name: "complete with edu", p: &domain.UserProfile{FullName: &name, ProfessionalSummary: &summary, EducationHistory: []domain.EducationHistory{{InstitutionName: "UCL", Degree: "BSc"}}}, want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := domain.IsProfileComplete(tc.p); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDeriveUKWorkAuthFlags(t *testing.T) {
	tests := []struct {
		in      string
		wantRTW bool
		wantSp  bool
	}{
		{in: domain.WorkAuthUKCitizenSettled, wantRTW: true, wantSp: false},
		{in: domain.WorkAuthGraduateRoute, wantRTW: true, wantSp: false},
		{in: domain.WorkAuthOther, wantRTW: true, wantSp: false},
		{in: domain.WorkAuthStudentVisa, wantRTW: true, wantSp: true},
		{in: domain.WorkAuthSkilledWorkerNeeded, wantRTW: false, wantSp: true},
		{in: "", wantRTW: true, wantSp: false},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			rtw, sp := domain.DeriveUKWorkAuthFlags(tc.in)
			if rtw != tc.wantRTW || sp != tc.wantSp {
				t.Fatalf("DeriveUKWorkAuthFlags(%q) = (%v, %v), want (%v, %v)", tc.in, rtw, sp, tc.wantRTW, tc.wantSp)
			}
		})
	}
}

func TestValidateCVStoragePath_BlocksIDORAndTraversal(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		uid     string
		wantErr error
	}{
		{name: "valid caller cv path", path: "users/fb_caller/cvs/abc_123_cv.pdf", uid: "fb_caller", wantErr: nil},
		{name: "cross-user IDOR blocked with 403", path: "users/fb_victim/cvs/secret.pdf", uid: "fb_caller", wantErr: domain.ErrForbidden},
		{name: "wrong folder blocked with 403", path: "users/fb_caller/profile_pictures/pic.png", uid: "fb_caller", wantErr: domain.ErrForbidden},
		{name: "dotdot traversal blocked with 400", path: "users/fb_caller/cvs/../../fb_victim/cvs/a.pdf", uid: "fb_caller", wantErr: domain.ErrInvalidInput},
		{name: "leading slash blocked with 400", path: "/users/fb_caller/cvs/a.pdf", uid: "fb_caller", wantErr: domain.ErrInvalidInput},
		{name: "nested subpath blocked with 400", path: "users/fb_caller/cvs/sub/a.pdf", uid: "fb_caller", wantErr: domain.ErrInvalidInput},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := domain.ValidateCVStoragePath(tc.path, tc.uid)
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("got err %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestValidateCVFileURLAndMimeType(t *testing.T) {
	if err := domain.ValidateCVFileURL("https://firebasestorage.googleapis.com/v0/b/discareer-dev.firebasestorage.app/o/users%2Fuid%2Fcvs%2Fcv.pdf?alt=media"); err != nil {
		t.Fatalf("expected valid firebase storage url, got %v", err)
	}
	for _, bad := range []string{"http://firebasestorage.googleapis.com/x", "javascript:alert(1)", "https://evil.example.com/cv.pdf"} {
		if err := domain.ValidateCVFileURL(bad); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput for %q, got %v", bad, err)
		}
	}
	for _, okMime := range []string{domain.MIMEApplicationPDF, domain.MIMEApplicationDOCX, domain.MIMEImagePNG, domain.MIMEImageJPEG, domain.MIMEImageWEBP} {
		if err := domain.ValidateCVMimeType(okMime); err != nil {
			t.Fatalf("expected allowed mime %q, got %v", okMime, err)
		}
	}
	if err := domain.ValidateCVMimeType("application/msword"); !errors.Is(err, domain.ErrUnsupportedMediaType) {
		t.Fatalf("expected ErrUnsupportedMediaType for .doc, got %v", err)
	}
}

func buildTestDOCX(t *testing.T, xmlBody string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatalf("zip create: %v", err)
	}
	if _, err := w.Write([]byte(xmlBody)); err != nil {
		t.Fatalf("zip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func TestExtractDOCXText_NormalAndZipBombCap(t *testing.T) {
	t.Run("extracts paragraphs cleanly", func(t *testing.T) {
		raw := buildTestDOCX(t, `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:body>
    <w:p><w:r><w:t>Ada Lovelace</w:t></w:r></w:p>
    <w:p><w:r><w:t>Senior Go Engineer</w:t></w:r></w:p>
  </w:body>
</w:document>`)
		got, err := domain.ExtractDOCXText(raw)
		if err != nil {
			t.Fatalf("ExtractDOCXText: %v", err)
		}
		if got != "Ada Lovelace\nSenior Go Engineer" {
			t.Fatalf("got %q, want %q", got, "Ada Lovelace\nSenior Go Engineer")
		}
	})

	t.Run("rejects decompressed payload over 15MB zip-bomb cap", func(t *testing.T) {
		huge := "<w:document><w:body><w:p><w:r><w:t>" + strings.Repeat("A", domain.MaxDOCXDecompressedBytes+1024) + "</w:t></w:r></w:p></w:body></w:document>"
		raw := buildTestDOCX(t, huge)
		if _, err := domain.ExtractDOCXText(raw); !errors.Is(err, domain.ErrFileTooLarge) {
			t.Fatalf("expected ErrFileTooLarge, got %v", err)
		}
	})
}

func TestValidateOptionalHTTPURL(t *testing.T) {
	okURL := "https://www.linkedin.com/in/ada-lovelace"
	empty := ""
	xss := "javascript:alert(1)"
	ftp := "ftp://files.example.com/cv"
	if err := domain.ValidateOptionalHTTPURL("linkedinUrl", nil); err != nil {
		t.Fatalf("nil should pass: %v", err)
	}
	if err := domain.ValidateOptionalHTTPURL("linkedinUrl", &empty); err != nil {
		t.Fatalf("empty should pass: %v", err)
	}
	if err := domain.ValidateOptionalHTTPURL("linkedinUrl", &okURL); err != nil {
		t.Fatalf("https should pass: %v", err)
	}
	for _, bad := range []string{xss, ftp, "not-a-url"} {
		b := bad
		if err := domain.ValidateOptionalHTTPURL("linkedinUrl", &b); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput for %q, got %v", bad, err)
		}
	}
}
