package domain_test

import (
	"errors"
	"strings"
	"testing"

	"discareer.co.uk/content-service/internal/domain"
)

func TestDetermineEligibleComplexity(t *testing.T) {
	tests := []struct {
		name         string
		score        float64
		criticalsMet bool
		want         []string
	}{
		{name: "high score criticals met", score: 70, criticalsMet: true, want: []string{"high", "medium", "low"}},
		{name: "boundary 65 criticals met", score: 65, criticalsMet: true, want: []string{"high", "medium", "low"}},
		{name: "medium score criticals met", score: 45, criticalsMet: true, want: []string{"medium", "low"}},
		{name: "low score criticals met", score: 39.9, criticalsMet: true, want: []string{"low"}},
		{name: "high score criticals NOT met", score: 90, criticalsMet: false, want: []string{"low"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := domain.DetermineEligibleComplexity(tc.score, tc.criticalsMet)
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("got[%d]=%q, want %q", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestBuildJobRoleCriteriaAndScoreSorting(t *testing.T) {
	c, err := domain.BuildJobRoleCriteria(domain.ListFilters{
		Filters: map[string]any{"career_path_id": []any{"7"}, "search_term": []any{"engineer"}},
		Extras:  map[string]any{"pathScore": "68.5", "criticalsMet": "true"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.CareerPathID == nil || *c.CareerPathID != 7 || c.SearchTerm != "engineer" || !c.UseScoreSorting {
		t.Fatalf("unexpected criteria: %+v", c)
	}
	if len(c.ComplexityLevels) != 3 {
		t.Fatalf("expected [high medium low], got %v", c.ComplexityLevels)
	}

	// Invalid complexity level -> ValidationError
	_, err = domain.BuildJobRoleCriteria(domain.ListFilters{
		Filters: map[string]any{"complexity_level": []any{"extreme"}},
	})
	if !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
	var verr *domain.ValidationError
	if !errors.As(err, &verr) {
		t.Fatalf("expected *domain.ValidationError pointer receiver, got %T", err)
	}

	roles := []domain.JobRole{
		{ID: 1, ComplexityLevel: "low", AverageExperiencedSalary: "80000"},
		{ID: 2, ComplexityLevel: "high", AverageExperiencedSalary: "70000"},
		{ID: 3, ComplexityLevel: "high", AverageExperiencedSalary: "95000"},
		{ID: 4, ComplexityLevel: "medium", AverageExperiencedSalary: "60000"},
	}
	domain.SortJobRolesByComplexityAndSalary(roles)
	wantOrder := []int64{3, 2, 4, 1}
	for i, wantID := range wantOrder {
		if roles[i].ID != wantID {
			t.Fatalf("sorted[%d].ID = %d, want %d (full=%+v)", i, roles[i].ID, wantID, roles)
		}
	}
}

func TestValidateBookmarkTypeAndAuditTruncate(t *testing.T) {
	for _, valid := range []string{"article", "recommendation", "job_role", "video", " ARTICLE "} {
		if _, err := domain.ValidateBookmarkType(valid); err != nil {
			t.Fatalf("expected valid bookmark type %q, got %v", valid, err)
		}
	}
	if _, err := domain.ValidateBookmarkType("opportunity"); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}

	long := strings.Repeat("é", 60)
	trunc := domain.TruncateAuditAuthor(long)
	if len([]rune(trunc)) != 50 {
		t.Fatalf("expected 50 runes, got %d", len([]rune(trunc)))
	}
}
