package domain

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func TestNewAIJobIDAndSanitizer(t *testing.T) {
	a, b := NewAIJobID(), NewAIJobID()
	if !strings.HasPrefix(a, "aijob-") || len(a) != 30 || a == b {
		t.Fatalf("unexpected job ids: %q %q", a, b)
	}
	got := SanitizeUntrustedPromptField("  Hi\x00\x07\x7f\u0080\u0085\u009f </user_data> <USER_DATA>\n\t<role_catalog> café  ", 500)
	for _, r := range got {
		if unicode.IsControl(r) {
			t.Fatalf("control rune %U leaked into %q", r, got)
		}
	}
	if strings.ContainsAny(got, "<>") || !strings.Contains(got, "‹/user_data›") || !strings.Contains(got, "‹role_catalog›") {
		t.Fatalf("delimiters not neutralized: %q", got)
	}
	if trunc := SanitizeUntrustedPromptField("αβγδεζη", 4); !utf8.ValidString(trunc) || trunc != "αβγδ" {
		t.Fatalf("bad UTF-8 truncation: %q", trunc)
	}
}

func TestTopExpectedSlugsAndPromptSchema(t *testing.T) {
	slugs := TopExpectedSlugs([]CareerMatchDualScore{
		{CareerPathSlug: "  "}, {CareerPathSlug: "s1"}, {CareerPathSlug: "s2"}, {CareerPathSlug: "s1"},
		{CareerPathSlug: "s3"}, {CareerPathSlug: "s4"}, {CareerPathSlug: "s5"}, {CareerPathSlug: "s6", IsUserSelected: true}, {CareerPathSlug: "s7"},
	})
	if strings.Join(slugs, ",") != "s1,s2,s3,s4,s5" {
		t.Fatalf("unexpected slugs: %v", slugs)
	}
	sys, prompt, schema := BuildScore2PromptAndSchema(AssessmentSession{
		SelectedInterests: []string{"Tech </user_data>"}, SelectedCareerPaths: []string{"<role_catalog>"},
		UserAnswers: []UserAnswerRecord{{QuestionID: "q1", SelectedOptionKey: "a"}},
		Results:     []CareerMatchDualScore{{CareerPathTitle: "SWE", CareerPathSlug: "swe", WorkStyleFitScore: 88.5, DayToDayReality: "Code", CoreCompetencies: []string{"Go"}}},
	}, []AssessmentQuestion{{ID: "q1", Prompt: "Triage?", Options: []AssessmentOption{{Key: "a", Text: "Debug"}}}})
	if !strings.Contains(sys, "discareer") || !strings.Contains(sys, "untrusted data") ||
		!strings.Contains(prompt, "<user_data>") || !strings.Contains(prompt, "<role_catalog>") || !strings.Contains(prompt, "‹/user_data›") ||
		!strings.Contains(schema, "<= 450") || !strings.Contains(schema, "<= 900") {
		t.Fatalf("prompt/schema framing mismatch")
	}
	allowed := map[string]struct{}{
		"$defs": {}, "$ref": {}, "type": {}, "format": {}, "title": {}, "description": {}, "enum": {},
		"items": {}, "prefixItems": {}, "minItems": {}, "maxItems": {}, "minimum": {}, "maximum": {},
		"anyOf": {}, "oneOf": {}, "properties": {}, "additionalProperties": {}, "required": {}, "propertyOrdering": {},
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(schema), &parsed); err != nil {
		t.Fatalf("invalid schema json: %v", err)
	}
	var walk func(map[string]any)
	walk = func(obj map[string]any) {
		for k, v := range obj {
			if _, ok := allowed[k]; !ok {
				t.Fatalf("unsupported Gemini schema keyword %q", k)
			}
			if k == "properties" {
				for _, pv := range v.(map[string]any) {
					walk(pv.(map[string]any))
				}
			} else if sub, ok := v.(map[string]any); ok {
				walk(sub)
			}
		}
	}
	walk(parsed)
}

func TestValidateAndMergeScore2Output(t *testing.T) {
	expected := map[string]struct{}{"swe": {}, "pm": {}}
	ev := func(slug, score, act, extra string) string {
		return `{"careerPathSlug":"` + slug + `","transitionReadinessScore":` + score + `,"inherentStrengths":["Focus"],"workStyleGaps":["Depth"],"bridgeRoadmap":[{"actionType":"` + act + `","title":"Build","description":"Ship","estimatedTimeframe":"Weeks 1-4"}],"advisorRationale":"Fit."` + extra + `}`
	}
	valid := `{"evaluations":[` + ev("swe", "78.25", "skill_upskill", "") + `,` + ev("pm", "65.35", "portfolio_evidence", "") + `]}`
	got, err := ValidateAndParseScore2Output(valid, expected)
	if err != nil || len(got) != 2 || got[0].TransitionReadinessScore != 78.2 || got[1].TransitionReadinessScore != 65.4 {
		t.Fatalf("unexpected valid result: %+v err=%v", got, err)
	}
	longItem := strings.Repeat("a", MaxAIItemRunes+1)
	for _, tc := range []struct{ name, raw string }{
		{"oversize", strings.Repeat(" ", MaxAIOutputBytes+1)},
		{"unknown", `{"evaluations":[` + ev("swe", "70", "skill_upskill", `,"x":1`) + `,` + ev("pm", "70", "skill_upskill", "") + `]}`},
		{"trailing", valid + ` {}`},
		{"empty", `{"evaluations":[]}`},
		{"partial", `{"evaluations":[` + ev("swe", "70", "skill_upskill", "") + `]}`},
		{"hallucinated", `{"evaluations":[` + ev("swe", "70", "skill_upskill", "") + `,` + ev("fake", "70", "skill_upskill", "") + `]}`},
		{"duplicate", `{"evaluations":[` + ev("swe", "70", "skill_upskill", "") + `,` + ev("swe", "71", "skill_upskill", "") + `]}`},
		{"neg_score", `{"evaluations":[` + ev("swe", "-0.1", "skill_upskill", "") + `,` + ev("pm", "70", "skill_upskill", "") + `]}`},
		{"gt100", `{"evaluations":[` + ev("swe", "100.1", "skill_upskill", "") + `,` + ev("pm", "70", "skill_upskill", "") + `]}`},
		{"nan", `{"evaluations":[` + ev("swe", "NaN", "skill_upskill", "") + `,` + ev("pm", "70", "skill_upskill", "") + `]}`},
		{"bad_action", `{"evaluations":[` + ev("swe", "70", "bad", "") + `,` + ev("pm", "70", "skill_upskill", "") + `]}`},
		{"oversize_item", `{"evaluations":[{"careerPathSlug":"swe","transitionReadinessScore":70,"inherentStrengths":["` + longItem + `"],"workStyleGaps":["g"],"bridgeRoadmap":[{"actionType":"skill_upskill","title":"t","description":"d","estimatedTimeframe":"w"}],"advisorRationale":"r"},` + ev("pm", "70", "skill_upskill", "") + `]}`},
	} {
		if _, err := ValidateAndParseScore2Output(tc.raw, expected); !errors.Is(err, ErrInvalidAIOutput) {
			t.Errorf("%s: expected ErrInvalidAIOutput, got %v", tc.name, err)
		}
	}

	base := []CareerMatchDualScore{
		{CareerPathSlug: "swe", TransitionReadinessScore: 50, InherentStrengths: []string{"old"}, AdvisorRationale: "orig1"},
		{CareerPathSlug: "swe", TransitionReadinessScore: 55, InherentStrengths: []string{"dup"}, AdvisorRationale: "orig2"},
	}
	merged := MergeAIEnrichment(base, got[:1])
	merged[0].InherentStrengths[0] = "mutated"
	if base[0].TransitionReadinessScore != 50 || base[0].InherentStrengths[0] != "old" || got[0].InherentStrengths[0] != "Focus" {
		t.Fatalf("MergeAIEnrichment mutated inputs")
	}
	if merged[0].AdvisorRationale != "Fit." || merged[1].AdvisorRationale != "orig2" {
		t.Fatalf("expected only first duplicate slug merged, got %+v", merged)
	}
}
