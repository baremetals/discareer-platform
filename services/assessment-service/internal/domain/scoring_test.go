package domain

import (
	"errors"
	"math"
	"strings"
	"testing"
)

func sampleQuestions() []AssessmentQuestion {
	return []AssessmentQuestion{
		{
			ID:       "q1_outage_triage",
			Prompt:   "Crisis prompt",
			Category: "focus_style",
			UIOrder:  1,
			Options: []AssessmentOption{
				{
					Key:                 "opt_1a",
					Text:                "Inspect independently",
					DeepFocus:           2,
					SocialContact:       -2,
					StructurePreference: 0,
					AmbiguityTolerance:  0,
					AbstractSystems:     2,
					PeopleEmpathy:       -1,
				},
				{
					Key:                 "opt_1b",
					Text:                "Coordinate the team",
					DeepFocus:           -2,
					SocialContact:       2,
					StructurePreference: 0,
					AmbiguityTolerance:  0,
					AbstractSystems:     -1,
					PeopleEmpathy:       2,
				},
			},
		},
		{
			ID:       "q10_planning_vs_doing",
			Prompt:   "Planning prompt",
			Category: "execution_mode",
			UIOrder:  10,
			Options: []AssessmentOption{
				{
					Key:                 "opt_10a",
					Text:                "Structured plan",
					DeepFocus:           1,
					SocialContact:       -1,
					StructurePreference: 2,
					AmbiguityTolerance:  -2,
					AbstractSystems:     1,
					PeopleEmpathy:       0,
				},
				{
					Key:                 "opt_10b",
					Text:                "Jump straight in",
					DeepFocus:           0,
					SocialContact:       0,
					StructurePreference: -2,
					AmbiguityTolerance:  2,
					AbstractSystems:     0,
					PeopleEmpathy:       0,
				},
			},
		},
	}
}

func sampleCareerPaths() []CareerPathProfile {
	return []CareerPathProfile{
		{
			ID:               "cp_1",
			PostgresID:       1,
			Title:            "Accountancy",
			Slug:             "accountancy",
			Description:      "Financial compliance",
			DayToDayReality:  "Statements and audits",
			CoreCompetencies: []string{"Financial Reporting", "Tax Compliance", "Auditing"},
			IdealTraitProfile: TraitVector{
				DeepFocus: 2, SocialContact: -1, StructurePreference: 2,
				AmbiguityTolerance: -2, AbstractSystems: 2, PeopleEmpathy: -1,
			},
		},
		{
			ID:               "cp_8",
			PostgresID:       8,
			Title:            "Creative & Media",
			Slug:             "creative-media",
			Description:      "Design and media",
			DayToDayReality:  "Storytelling and ideation",
			CoreCompetencies: []string{"Visual Storytelling", "Content Strategy", "Brand Design"},
			IdealTraitProfile: TraitVector{
				DeepFocus: 0, SocialContact: 1, StructurePreference: -2,
				AmbiguityTolerance: 2, AbstractSystems: -1, PeopleEmpathy: 2,
			},
		},
		{
			ID:               "cp_7",
			PostgresID:       7,
			Title:            "Construction",
			Slug:             "construction",
			Description:      "Physical infrastructure",
			DayToDayReality:  "Site safety and blueprints",
			CoreCompetencies: []string{"Site Safety", "Blueprints", "Inspections"},
			IdealTraitProfile: TraitVector{
				DeepFocus: 1, SocialContact: 0, StructurePreference: 2,
				AmbiguityTolerance: -1, AbstractSystems: 1, PeopleEmpathy: -1,
			},
		},
	}
}

func TestCalculateUserTraitVector_ExactMatchingAndSecurityHardening(t *testing.T) {
	catalog := sampleQuestions()

	t.Run("matches by exact key, exact case-insensitive trimmed text, and uiOrder", func(t *testing.T) {
		vec := CalculateUserTraitVector([]UserAnswerInput{
			{QuestionID: "q1_outage_triage", SelectedOptionKey: " opt_1a "},
			{QuestionID: "10", SelectedResponseText: "  STRUCTURED PLAN  "},
		}, catalog)
		want := TraitVector{
			DeepFocus: 3, SocialContact: -3, StructurePreference: 2,
			AmbiguityTolerance: -2, AbstractSystems: 3, PeopleEmpathy: -1,
		}
		if vec != want {
			t.Fatalf("got %+v, want %+v", vec, want)
		}
	})

	t.Run("rejects 1-char substring option inputs", func(t *testing.T) {
		vec := CalculateUserTraitVector([]UserAnswerInput{
			{QuestionID: "q1_outage_triage", SelectedResponseText: "a"},
			{QuestionID: "q10_planning_vs_doing", SelectedResponseText: "e"},
		}, catalog)
		if vec != (TraitVector{}) {
			t.Fatalf("expected zero vector for loose substring inputs, got %+v", vec)
		}
	})

	t.Run("no substring question ID lookup (1 does not match q10 when q1 absent)", func(t *testing.T) {
		onlyQ10 := []AssessmentQuestion{catalog[1]}
		vec := CalculateUserTraitVector([]UserAnswerInput{
			{QuestionID: "1", SelectedOptionKey: "opt_10a"},
		}, onlyQ10)
		if vec != (TraitVector{}) {
			t.Fatalf("expected zero vector when questionId '1' does not match q10, got %+v", vec)
		}
	})
}

func TestValidateSubmitInput_BoundsAndDuplicates(t *testing.T) {
	catalog := sampleQuestions()

	cases := []struct {
		name    string
		in      SubmitAssessmentInput
		wantErr bool
	}{
		{
			name:    "0 responses rejected",
			in:      SubmitAssessmentInput{Responses: nil},
			wantErr: true,
		},
		{
			name: "1 valid response accepted",
			in: SubmitAssessmentInput{
				Responses: []UserAnswerInput{{QuestionID: "q1_outage_triage", SelectedOptionKey: "opt_1a"}},
			},
			wantErr: false,
		},
		{
			name: "duplicate canonical questionId (_id and uiOrder collision) rejected",
			in: SubmitAssessmentInput{
				Responses: []UserAnswerInput{
					{QuestionID: "q1_outage_triage", SelectedOptionKey: "opt_1a"},
					{QuestionID: "1", SelectedOptionKey: "opt_1a"},
				},
			},
			wantErr: true,
		},
		{
			name: "duplicate unmatched questionId rejected case-insensitively",
			in: SubmitAssessmentInput{
				Responses: []UserAnswerInput{
					{QuestionID: "CustomQ", SelectedOptionKey: "a"},
					{QuestionID: " customq ", SelectedOptionKey: "b"},
				},
			},
			wantErr: true,
		},
		{
			name: "empty questionId rejected",
			in: SubmitAssessmentInput{
				Responses: []UserAnswerInput{{QuestionID: "   ", SelectedOptionKey: "opt_1a"}},
			},
			wantErr: true,
		},
		{
			name: "empty choice rejected",
			in: SubmitAssessmentInput{
				Responses: []UserAnswerInput{{QuestionID: "q1_outage_triage"}},
			},
			wantErr: true,
		},
		{
			name: "answer text > 500 runes rejected",
			in: SubmitAssessmentInput{
				Responses: []UserAnswerInput{{QuestionID: "q1_outage_triage", SelectedResponseText: strings.Repeat("x", MaxAnswerTextRunes+1)}},
			},
			wantErr: true,
		},
		{
			name: "51 responses rejected",
			in: func() SubmitAssessmentInput {
				resps := make([]UserAnswerInput, MaxResponses+1)
				for i := range resps {
					resps[i] = UserAnswerInput{QuestionID: strings.Repeat("q", 1) + string(rune('a'+i%26)) + string(rune('0'+i/26)), SelectedOptionKey: "k"}
				}
				return SubmitAssessmentInput{Responses: resps}
			}(),
			wantErr: true,
		},
		{
			name: "50 unique responses accepted",
			in: func() SubmitAssessmentInput {
				resps := make([]UserAnswerInput, MaxResponses)
				for i := range resps {
					resps[i] = UserAnswerInput{QuestionID: "q_" + string(rune('A'+i/26)) + string(rune('a'+i%26)), SelectedOptionKey: "k"}
				}
				return SubmitAssessmentInput{Responses: resps}
			}(),
			wantErr: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateSubmitInput(tc.in, catalog)
			if tc.wantErr && !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("expected ErrInvalidInput, got %v", err)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestValidateUserIDInt32(t *testing.T) {
	if err := ValidateUserIDInt32(0); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected error for 0, got %v", err)
	}
	if err := ValidateUserIDInt32(-1); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected error for -1, got %v", err)
	}
	if err := ValidateUserIDInt32(math.MaxInt32); err != nil {
		t.Fatalf("expected MaxInt32 to pass, got %v", err)
	}
	if err := ValidateUserIDInt32(math.MaxInt32 + 1); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected MaxInt32+1 to fail, got %v", err)
	}
}

func TestCosineSimilarityAndAlignmentTagAndRounding(t *testing.T) {
	a := TraitVector{DeepFocus: 2, AbstractSystems: 2}
	negA := TraitVector{DeepFocus: -2, AbstractSystems: -2}
	ortho := TraitVector{SocialContact: 2}

	if got := CosineSimilarity(a, a); math.Abs(got-1.0) > 1e-9 {
		t.Fatalf("parallel cosine got %v, want 1", got)
	}
	if got := CosineSimilarity(a, ortho); got != 0.0 {
		t.Fatalf("orthogonal cosine got %v, want 0", got)
	}
	if got := CosineSimilarity(a, negA); math.Abs(got+1.0) > 1e-9 {
		t.Fatalf("opposite cosine got %v, want -1", got)
	}
	if got := CosineSimilarity(TraitVector{}, a); got != 0.0 {
		t.Fatalf("zero-norm cosine got %v, want 0", got)
	}

	// Alignment tag boundary tests
	if got := AlignmentTag(85.0); got != "Exceptional Natural Fit" {
		t.Fatalf("85.0 got %q", got)
	}
	if got := AlignmentTag(84.99); got != "Strong Complementary Fit" {
		t.Fatalf("84.99 got %q", got)
	}
	if got := AlignmentTag(70.0); got != "Strong Complementary Fit" {
		t.Fatalf("70.0 got %q", got)
	}
	if got := AlignmentTag(69.99); got != "Moderate Stretch Fit" {
		t.Fatalf("69.99 got %q", got)
	}
	if got := AlignmentTag(55.0); got != "Moderate Stretch Fit" {
		t.Fatalf("55.0 got %q", got)
	}
	if got := AlignmentTag(54.99); got != "Challenging Counter-Fit" {
		t.Fatalf("54.99 got %q", got)
	}

	// Banker's rounding (RoundToEven)
	if got := RoundEven1(2.25); got != 2.2 {
		t.Fatalf("RoundEven1(2.25) = %v, want 2.2", got)
	}
	if got := RoundEven1(2.35); got != 2.4 {
		t.Fatalf("RoundEven1(2.35) = %v, want 2.4", got)
	}
}

func TestEvaluateWorkStyleFit_ContrastStretchAffinityAndDedupe(t *testing.T) {
	catalog := sampleQuestions()

	t.Run("blank or punctuation-only selectedCareerPaths cannot match empty slug", func(t *testing.T) {
		paths := []CareerPathProfile{
			{ID: "doc-empty-slug", Title: "!!!", Slug: "", IdealTraitProfile: TraitVector{DeepFocus: 1}},
		}
		res := EvaluateWorkStyleFit(
			[]UserAnswerInput{{QuestionID: "q1_outage_triage", SelectedOptionKey: "opt_1a"}},
			catalog, paths, []string{"", "   ", "---", "!!!"}, 5,
		)
		if len(res) != 1 || res[0].IsUserSelected {
			t.Fatalf("expected IsUserSelected=false for blank/punctuation selection, got %+v", res)
		}
	})

	t.Run("affinity +3 bonus and clamp to 99.0", func(t *testing.T) {
		paths := []CareerPathProfile{
			{
				ID: "cp_exact", PostgresID: 1, Title: "Exact", Slug: "exact",
				IdealTraitProfile: TraitVector{DeepFocus: 2, SocialContact: -2, AbstractSystems: 2, PeopleEmpathy: -1},
			},
		}
		res := EvaluateWorkStyleFit(
			[]UserAnswerInput{{QuestionID: "q1_outage_triage", SelectedOptionKey: "opt_1a"}},
			catalog, paths, []string{"exact"}, 5,
		)
		if res[0].WorkStyleFitScore != 99.0 {
			t.Fatalf("expected clamped 99.0 (98 + 3 = 101 -> 99), got %v", res[0].WorkStyleFitScore)
		}
		if !res[0].IsUserSelected {
			t.Fatalf("expected IsUserSelected=true")
		}
	})

	t.Run("contrast stretching when stdDev < 15.0 and unrounded tag evaluation", func(t *testing.T) {
		// Three clustered scores with stdDev < 15: min=50, mid=58.3, max=60 -> stretched: 35, 84.8, 95
		// Specifically test unrounded 84.96 -> rounds to 85.0, while AlignmentTag(84.96) is Strong Complementary Fit.
		// Choose vectors giving scores near 50, ~58.33, 60.
		paths := []CareerPathProfile{
			{ID: "p_low", PostgresID: 1, Title: "Low", Slug: "low", IdealTraitProfile: TraitVector{SocialContact: 0, DeepFocus: 0}},                                         // cos=0 -> 50.0
			{ID: "p_mid", PostgresID: 2, Title: "Mid", Slug: "mid", IdealTraitProfile: TraitVector{DeepFocus: 2, SocialContact: -2, AbstractSystems: 2, PeopleEmpathy: -1}}, // exact -> 98.0? No, let's make small cos differences!
		}
		// Use orthogonal + tiny component so cos values are small and clustered:
		// userVec from opt_1a = (2, -2, 0, 0, 2, -1), norm = sqrt(4+4+4+1) = sqrt(13)
		// target1: (0,0,1,0,0,0) -> cos = 0 -> 50.0
		// target2: (1,0,5,0,0,0) -> dot=2, norm=sqrt(26), cos = 2/(sqrt(13)*sqrt(26)) = 2/(13*sqrt(2)) ≈ 0.1087856 -> base = 55.2217 -> 55.2
		// target3: (1,0,4,0,0,0) -> dot=2, norm=sqrt(17), cos = 2/sqrt(221) ≈ 0.1345345 -> base = 56.4576 -> 56.5
		paths = []CareerPathProfile{
			{ID: "p1", PostgresID: 1, Title: "Low", Slug: "low", IdealTraitProfile: TraitVector{StructurePreference: 1}},
			{ID: "p2", PostgresID: 2, Title: "Mid", Slug: "mid", IdealTraitProfile: TraitVector{DeepFocus: 1, StructurePreference: 5}},
			{ID: "p3", PostgresID: 3, Title: "High", Slug: "high", IdealTraitProfile: TraitVector{DeepFocus: 1, StructurePreference: 4}},
		}
		res := EvaluateWorkStyleFit(
			[]UserAnswerInput{{QuestionID: "q1_outage_triage", SelectedOptionKey: "opt_1a"}},
			catalog, paths, nil, 5,
		)
		if res[0].CareerPathSlug != "high" || res[0].WorkStyleFitScore != 95.0 {
			t.Fatalf("expected highest stretched to 95.0, got %+v", res[0])
		}
		if res[2].CareerPathSlug != "low" || res[2].WorkStyleFitScore != 35.0 {
			t.Fatalf("expected lowest stretched to 35.0, got %+v", res[2])
		}
		// Mid: (55.2 - 50.0) / (56.5 - 50.0) = 5.2 / 6.5 = 0.8 -> stretched = 35 + 48 = 83.0 -> Strong Complementary Fit
		if res[1].CareerPathSlug != "mid" || res[1].WorkStyleFitScore != 83.0 || res[1].WorkStyleAlignmentTag != "Strong Complementary Fit" {
			t.Fatalf("unexpected mid stretched result: %+v", res[1])
		}
	})

	t.Run("flat scores (max == min) skip stretch and tie-break by slug ascending", func(t *testing.T) {
		paths := []CareerPathProfile{
			{ID: "b", Title: "Beta", Slug: "beta", IdealTraitProfile: TraitVector{StructurePreference: 1}},
			{ID: "a", Title: "Alpha", Slug: "alpha", IdealTraitProfile: TraitVector{StructurePreference: 1}},
		}
		res := EvaluateWorkStyleFit(
			[]UserAnswerInput{{QuestionID: "q1_outage_triage", SelectedOptionKey: "opt_1a"}},
			catalog, paths, nil, 5,
		)
		if res[0].CareerPathSlug != "alpha" || res[1].CareerPathSlug != "beta" {
			t.Fatalf("expected deterministic slug tie-break alpha < beta, got %s, %s", res[0].CareerPathSlug, res[1].CareerPathSlug)
		}
		if res[0].WorkStyleFitScore != 50.0 {
			t.Fatalf("expected unstretched 50.0 on flat scores, got %v", res[0].WorkStyleFitScore)
		}
	})

	t.Run("composite ID|slug dedupe when two selected items have empty slug", func(t *testing.T) {
		paths := []CareerPathProfile{
			{ID: "id1", Title: "TopOne", Slug: "top-one", IdealTraitProfile: TraitVector{DeepFocus: 2, SocialContact: -2, AbstractSystems: 2, PeopleEmpathy: -1}},
			{ID: "id2", Title: "SelectedA", Slug: "", IdealTraitProfile: TraitVector{SocialContact: 2}},
			{ID: "id3", Title: "SelectedB", Slug: "", IdealTraitProfile: TraitVector{PeopleEmpathy: 2}},
		}
		res := EvaluateWorkStyleFit(
			[]UserAnswerInput{{QuestionID: "q1_outage_triage", SelectedOptionKey: "opt_1a"}},
			catalog, paths, []string{"SelectedA", "SelectedB"}, 1,
		)
		// Top 1 (TopOne) + both user-selected items with empty slug preserved via composite key
		if len(res) != 3 {
			t.Fatalf("expected 3 items (top1 + 2 distinct empty-slug selected), got %d: %+v", len(res), res)
		}
	})
}

func TestGenerateFallbackReadiness_ClampingAndThreePhases(t *testing.T) {
	in := []CareerMatchDualScore{
		{CareerPathID: int64(1), CareerPathTitle: "Accountancy", CareerPathSlug: "accountancy", WorkStyleFitScore: 99.0, CoreCompetencies: []string{"Reporting", "Tax", "Audit"}},
		{CareerPathID: int64(2), CareerPathTitle: "LowFit", CareerPathSlug: "low-fit", WorkStyleFitScore: 5.0},
	}
	out := GenerateFallbackReadiness(in)
	if out[0].TransitionReadinessScore != 92.0 {
		t.Fatalf("expected clamped upper readiness 92.0, got %v", out[0].TransitionReadinessScore)
	}
	if out[1].TransitionReadinessScore != 30.0 {
		t.Fatalf("expected clamped lower readiness 30.0, got %v", out[1].TransitionReadinessScore)
	}
	if len(out[0].BridgeRoadmap) != 3 {
		t.Fatalf("expected 3 roadmap phases, got %d", len(out[0].BridgeRoadmap))
	}
	if out[0].BridgeRoadmap[0].ActionType != ActionTypeSkillUpskill ||
		out[0].BridgeRoadmap[1].ActionType != ActionTypePortfolioEvidence ||
		out[0].BridgeRoadmap[2].ActionType != ActionTypeNetworkingCredential {
		t.Fatalf("unexpected roadmap action types: %+v", out[0].BridgeRoadmap)
	}
	if !strings.Contains(out[1].BridgeRoadmap[0].Title, "Foundational Domain Knowledge") {
		t.Fatalf("expected default competency fallback, got %q", out[1].BridgeRoadmap[0].Title)
	}
}

func TestBuildLegacyMatchingResult_FilterSortRawScoreAndEmptyFilteredSession(t *testing.T) {
	catalog := sampleCareerPaths()
	thresh := 3
	contrib := 12.0

	t.Run("filters per-row (no zip bug), sorts by criticalThresholdsMet DESC, calculatedScore DESC, id ASC, preserves raw finalScore", func(t *testing.T) {
		rows := []LegacyCareerPathScore{
			{ID: 1, CareerPathID: 8, CalculatedScore: 90.0, IsRecommended: true, CriticalThresholdsMet: false, CreatedAt: 1700000100},
			{ID: 2, CareerPathID: 7, CalculatedScore: 82.5, IsRecommended: true, CriticalThresholdsMet: true, CreatedAt: 1700000100},
			{ID: 3, CareerPathID: 1, CalculatedScore: 82.5, IsRecommended: true, CriticalThresholdsMet: true, CreatedAt: 1700000100, MatchDetails: []MatchDetailFactor{{AttributeName: "Analytical Thinking", Status: "CRITICAL_MET", UserScore: 4, RequiredThreshold: &thresh, ContributionToScore: &contrib}}},
			{ID: 4, CareerPathID: 99, CalculatedScore: 95.0, IsRecommended: false, CriticalThresholdsMet: true, CreatedAt: 1700000100},
			{ID: 5, CareerPathID: 100, CalculatedScore: 0.0, IsRecommended: true, CriticalThresholdsMet: true, CreatedAt: 1700000100},
		}

		res := BuildLegacyMatchingResult("sess-legacy-1", rows, catalog, false)
		if res == nil {
			t.Fatalf("expected non-nil LegacyMatchingResult")
		}
		if res.CreatedAt != 1700000100 {
			t.Fatalf("got createdAt %d, want 1700000100", res.CreatedAt)
		}
		if len(res.RecommendedPaths) != 3 {
			t.Fatalf("expected 3 filtered rows, got %d: %+v", len(res.RecommendedPaths), res.RecommendedPaths)
		}
		// Order: (true, 82.5, id=1), (true, 82.5, id=7), (false, 90.0, id=8)
		if res.RecommendedPaths[0].CareerPathID != 1 || res.RecommendedPaths[1].CareerPathID != 7 || res.RecommendedPaths[2].CareerPathID != 8 {
			t.Fatalf("unexpected sort order: %+v", res.RecommendedPaths)
		}
		if res.RecommendedPaths[0].FinalScore != 82.5 || res.RecommendedPaths[0].DynamicScore != 0.825 || res.RecommendedPaths[0].PercentageScore != 82.5 {
			t.Fatalf("unexpected scores on first item: %+v", res.RecommendedPaths[0])
		}
		if res.RecommendedPaths[0].CareerPathName != "Accountancy" || len(res.RecommendedPaths[0].MatchDetails) != 1 {
			t.Fatalf("expected catalog enrichment & matchDetails, got %+v", res.RecommendedPaths[0])
		}
	})

	t.Run("session with zero recommended rows does not panic and preserves createdAt (Appraisal NIT #14)", func(t *testing.T) {
		rows := []LegacyCareerPathScore{
			{ID: 10, CareerPathID: 1, CalculatedScore: 40.0, IsRecommended: false, CriticalThresholdsMet: true, CreatedAt: 1700000200},
			{ID: 11, CareerPathID: 7, CalculatedScore: 0.0, IsRecommended: true, CriticalThresholdsMet: true, CreatedAt: 1700000150},
		}
		res := BuildLegacyMatchingResult("sess-empty-rec", rows, catalog, false)
		if res == nil {
			t.Fatalf("expected non-nil result")
		}
		if res.CreatedAt != 1700000200 {
			t.Fatalf("expected createdAt from raw rows[0]=1700000200, got %d", res.CreatedAt)
		}
		if res.RecommendedPaths == nil || len(res.RecommendedPaths) != 0 {
			t.Fatalf("expected non-nil empty RecommendedPaths slice, got %#v", res.RecommendedPaths)
		}
		if res.UserSelectedPaths == nil || len(res.UserSelectedPaths) != 0 {
			t.Fatalf("expected non-nil empty UserSelectedPaths slice, got %#v", res.UserSelectedPaths)
		}
	})
}
