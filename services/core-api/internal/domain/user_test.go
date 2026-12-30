package domain_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"discareer.co.uk/core-api/internal/domain"
)

func TestTruncateAuditActor(t *testing.T) {
	tests := []struct {
		name string
		in   string
		max  int
		want string
	}{
		{name: "blank defaults to system", in: "   ", max: 50, want: "system"},
		{name: "short unchanged", in: "Daniel Asante", max: 50, want: "Daniel Asante"},
		{name: "over 50 runes truncated safely", in: strings.Repeat("é", 65), max: 50, want: strings.Repeat("é", 50)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := domain.TruncateAuditActor(tc.in, tc.max)
			if got != tc.want {
				t.Fatalf("got %q (runes=%d), want %q", got, utf8.RuneCountInString(got), tc.want)
			}
			if utf8.RuneCountInString(got) > tc.max {
				t.Fatalf("exceeded max runes %d: %d", tc.max, utf8.RuneCountInString(got))
			}
		})
	}
}

func TestBuildCompletionStatus_TasksAndProgress(t *testing.T) {
	t.Run("take_questionnaire uses OR of has_taken_questionnaire and completionFlags", func(t *testing.T) {
		st := domain.BuildCompletionStatus(domain.CompletionSummary{
			HasAvatar:             true,
			HasTakenQuestionnaire: false,
			HasProfileData:        true,
			HasCVVersions:         false,
			Flags: map[string]bool{
				domain.CompletionFlagAssessment:   true,
				domain.CompletionFlagApplications: true,
			},
		})
		if len(st.Tasks) != 7 {
			t.Fatalf("got %d tasks, want 7", len(st.Tasks))
		}
		// 4 of 7 completed => round(4/7 * 100) = 57
		if st.Progress != 57 {
			t.Fatalf("got progress %d, want 57", st.Progress)
		}
		var foundTakeQ bool
		for _, task := range st.Tasks {
			if task.ID == "take_questionnaire" {
				foundTakeQ = true
				if !task.IsCompleted {
					t.Fatalf("expected take_questionnaire=true via completionFlags[has_assessment]")
				}
			}
		}
		if !foundTakeQ {
			t.Fatalf("missing take_questionnaire task")
		}
	})

	t.Run("all 7 completed yields 100", func(t *testing.T) {
		st := domain.BuildCompletionStatus(domain.CompletionSummary{
			HasAvatar:             true,
			HasTakenQuestionnaire: true,
			HasProfileData:        true,
			HasCVVersions:         true,
			Flags: map[string]bool{
				domain.CompletionFlagApplications:    true,
				domain.CompletionFlagRecommendations: true,
				domain.CompletionFlagConversations:   true,
			},
		})
		if st.Progress != 100 {
			t.Fatalf("got progress %d, want 100", st.Progress)
		}
	})
}

func TestIsValidCompletionFlag(t *testing.T) {
	for _, valid := range []string{"has_applications", "has_recommendations", "has_conversations", "has_assessment"} {
		if !domain.IsValidCompletionFlag(valid) {
			t.Fatalf("expected %q to be valid", valid)
		}
	}
	for _, invalid := range []string{"", "has_admin", "drop_table"} {
		if domain.IsValidCompletionFlag(invalid) {
			t.Fatalf("expected %q to be invalid", invalid)
		}
	}
}
