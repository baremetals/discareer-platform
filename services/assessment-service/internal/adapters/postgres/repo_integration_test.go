//go:build integration

package postgres

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"discareer.co.uk/assessment-service/internal/domain"
	"discareer.co.uk/testkit"
)

func TestPostgresAssessmentRepo_SessionsLegacyFallbacksAndINC010(t *testing.T) {
	ctx := context.Background()
	dbURL := testkit.StartPostgres(t)

	pool, err := NewPool(ctx, dbURL)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	defer pool.Close()

	schemaBytes, err := os.ReadFile("testdata/schema.sql")
	if err != nil {
		t.Fatalf("read schema.sql: %v", err)
	}
	if _, err := pool.Exec(ctx, string(schemaBytes)); err != nil {
		t.Fatalf("apply schema.sql: %v", err)
	}

	repo := NewAssessmentRepo(pool)

	// 1. Create two rapid sessions for user 42 (same timestamp -> session_id DESC tie-break) + one for user 99 (cross-user isolation).
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	s1 := domain.AssessmentSession{
		SessionID:           "11111111-1111-4111-8111-111111111111",
		UserID:              42,
		FirebaseID:          "fb_42",
		Status:              domain.StatusCompleted,
		IsAIEnriched:        false,
		SelectedInterests:   []string{"Finance"},
		SelectedCareerPaths: []string{"accountancy"},
		UserAnswers:         []domain.UserAnswerRecord{{QuestionID: "q1_outage_triage", SelectedOptionKey: "opt_1a"}},
		Results: []domain.CareerMatchDualScore{
			{
				CareerPathID:             int64(1),
				CareerPathTitle:          "Accountancy",
				CareerPathSlug:           "accountancy",
				WorkStyleFitScore:        88.4,
				TransitionReadinessScore: 84.6,
				WorkStyleAlignmentTag:    "Exceptional Natural Fit",
				CoreCompetencies:         []string{"Financial Reporting"},
				InherentStrengths:        []string{"Strength 1"},
				WorkStyleGaps:            []string{"Gap 1"},
				BridgeRoadmap: []domain.BridgeRoadmapAction{
					{ActionType: domain.ActionTypeSkillUpskill, Title: "Master Tax", Description: "Study", EstimatedTimeframe: "Weeks 1–4"},
				},
			},
		},
		CreatedAt: now,
		UpdatedAt: now,
	}
	s2 := s1
	s2.SessionID = "22222222-2222-4222-8222-222222222222"
	s2.Results = []domain.CareerMatchDualScore{
		{
			CareerPathID:             "sanity-doc-only",
			CareerPathTitle:          "Sanity Role",
			CareerPathSlug:           "sanity-role",
			WorkStyleFitScore:        75.0,
			TransitionReadinessScore: 72.5,
			WorkStyleAlignmentTag:    "Strong Complementary Fit",
		},
	}

	otherUser := s1
	otherUser.SessionID = "99999999-9999-4999-8999-999999999999"
	otherUser.UserID = 99
	otherUser.FirebaseID = "fb_99"
	otherUser.CreatedAt = now.Add(time.Minute)
	otherUser.UpdatedAt = now.Add(time.Minute)

	for _, s := range []domain.AssessmentSession{s1, s2, otherUser} {
		if err := repo.CreateSession(ctx, s); err != nil {
			t.Fatalf("CreateSession(%s): %v", s.SessionID, err)
		}
	}

	latest42, err := repo.GetLatestSessionByUserID(ctx, 42)
	if err != nil {
		t.Fatalf("GetLatestSessionByUserID(42): %v", err)
	}
	if latest42 == nil || latest42.SessionID != s2.SessionID {
		t.Fatalf("expected tie-broken session %s, got %+v", s2.SessionID, latest42)
	}
	if latest42.UserID != 42 || latest42.FirebaseID != "fb_42" {
		t.Fatalf("cross-user isolation failure: %+v", latest42)
	}
	if idStr, ok := latest42.Results[0].CareerPathID.(string); !ok || idStr != "sanity-doc-only" {
		t.Fatalf("expected string CareerPathID round-trip, got %#v", latest42.Results[0].CareerPathID)
	}

	// Verify missing user returns nil, nil
	none, err := repo.GetLatestSessionByUserID(ctx, 777)
	if err != nil || none != nil {
		t.Fatalf("expected nil session for user 777, got %+v err=%v", none, err)
	}

	// 2. Seed legacy user_responses with NULL selected_response_text & equal created_at tie-break (Appraisal #6 & #10)
	if _, err := pool.Exec(ctx, `
		INSERT INTO user_responses (user_id, assessment_session_id, question_id, selected_response_score, selected_response_text, created_at)
		VALUES
			(55, 'legacy-sess-old', 1, 3.0, 'Old answer', 1700000000),
			(55, 'legacy-sess-new', 1, 5.0, NULL, 1700000000),
			(55, 'legacy-sess-new', 2, 4.0, 'Agree', 1700000000);
	`); err != nil {
		t.Fatalf("seed legacy user_responses: %v", err)
	}

	legacyResps, err := repo.GetLatestLegacyResponses(ctx, 55)
	if err != nil {
		t.Fatalf("GetLatestLegacyResponses: %v", err)
	}
	if len(legacyResps) != 2 {
		t.Fatalf("expected 2 responses from tie-broken latest session, got %d: %+v", len(legacyResps), legacyResps)
	}
	if legacyResps[0].AssessmentSessionID != "legacy-sess-new" || legacyResps[0].SelectedResponseText != "" {
		t.Fatalf("expected COALESCE NULL selected_response_text -> '', got %+v", legacyResps[0])
	}

	// 3. Seed legacy user_career_path_scores with match_details, NULL critical_thresholds_met -> true (NIT #12), and tie-break
	if _, err := pool.Exec(ctx, `
		INSERT INTO user_career_path_scores (user_id, assessment_session_id, career_path_id, calculated_score, is_recommended, match_details, critical_thresholds_met, created_at)
		VALUES
			(55, 'legacy-cp-old', 1, 60.0, true, NULL, true, 1700000100),
			(55, 'legacy-cp-new', 1, 82.5, true, '[{"attribute_name":"Analytical Thinking","status":"CRITICAL_MET","user_score":4,"required_threshold":3,"contribution_to_score":12.0}]'::json, NULL, 1700000100),
			(55, 'legacy-cp-new', 8, 70.0, true, '[]'::json, false, 1700000100);
	`); err != nil {
		t.Fatalf("seed legacy user_career_path_scores: %v", err)
	}

	cpSessID, cpScores, err := repo.GetLatestLegacyCareerScores(ctx, 55)
	if err != nil {
		t.Fatalf("GetLatestLegacyCareerScores: %v", err)
	}
	if cpSessID != "legacy-cp-new" || len(cpScores) != 2 {
		t.Fatalf("expected tie-broken session legacy-cp-new with 2 rows, got %q len=%d", cpSessID, len(cpScores))
	}
	var foundNullCrit bool
	for _, sc := range cpScores {
		if sc.CareerPathID == 1 {
			foundNullCrit = true
			if !sc.CriticalThresholdsMet {
				t.Fatalf("NIT #12 VIOLATION: NULL critical_thresholds_met must default to true")
			}
			if len(sc.MatchDetails) != 1 || sc.MatchDetails[0].AttributeName != "Analytical Thinking" {
				t.Fatalf("expected decoded match_details, got %+v", sc.MatchDetails)
			}
		}
	}
	if !foundNullCrit {
		t.Fatalf("expected career_path_id=1 row in results")
	}

	// 4. Async AI enrichment persistence: NULLIF($12,''), NULL ai_job_id safety (HIGH-02), conditional updates, stale transition.
	var s1JobIsNull bool
	if err := pool.QueryRow(ctx, `SELECT ai_job_id IS NULL FROM assessment_sessions WHERE session_id = $1`, s1.SessionID).Scan(&s1JobIsNull); err != nil || !s1JobIsNull {
		t.Fatalf("HIGH-02: expected NULL ai_job_id for empty string, isNull=%v err=%v", s1JobIsNull, err)
	}
	evalNull, evalAI, evalFB := s1, s1, s1
	evalNull.SessionID, evalNull.Status, evalNull.AIJobID = "33333333-3333-4333-8333-333333333333", domain.StatusEvaluating, ""
	evalAI.SessionID, evalAI.Status, evalAI.AIJobID = "44444444-4444-4444-8444-444444444444", domain.StatusEvaluating, "aijob-0123456789abcdef01234567"
	evalFB.SessionID, evalFB.Status, evalFB.AIJobID = "55555555-5555-4555-8555-555555555555", domain.StatusEvaluating, "aijob-fedcba9876543210fedcba98"
	for _, s := range []domain.AssessmentSession{evalNull, evalAI, evalFB} {
		if err := repo.CreateSession(ctx, s); err != nil {
			t.Fatalf("CreateSession(%s): %v", s.SessionID, err)
		}
	}
	if ok, err := repo.CompleteSessionFallback(ctx, evalNull.SessionID, "", now); !errors.Is(err, domain.ErrInvalidInput) || ok {
		t.Fatalf("empty aiJobID must fail with ErrInvalidInput: ok=%v err=%v", ok, err)
	}
	if ok, err := repo.CompleteSessionFallback(ctx, evalNull.SessionID, "aijob-wrong", now); err != nil || ok {
		t.Fatalf("mismatched aiJobID against NULL row must return false: ok=%v err=%v", ok, err)
	}
	if loaded, err := repo.GetSessionByID(ctx, evalAI.SessionID); err != nil || loaded == nil || loaded.AIJobID != evalAI.AIJobID {
		t.Fatalf("GetSessionByID round-trip failed: %+v err=%v", loaded, err)
	}
	if ok, err := repo.CompleteSessionWithAI(ctx, evalAI.SessionID, "aijob-stale", evalAI.Results, now); err != nil || ok {
		t.Fatalf("stale job must not update: ok=%v err=%v", ok, err)
	}
	enriched := append([]domain.CareerMatchDualScore{}, evalAI.Results...)
	enriched[0].TransitionReadinessScore = 91.5
	if ok, err := repo.CompleteSessionWithAI(ctx, evalAI.SessionID, evalAI.AIJobID, enriched, now.Add(time.Second)); err != nil || !ok {
		t.Fatalf("CompleteSessionWithAI expected true: ok=%v err=%v", ok, err)
	}
	if ok, err := repo.CompleteSessionWithAI(ctx, evalAI.SessionID, evalAI.AIJobID, enriched, now.Add(2*time.Second)); err != nil || ok {
		t.Fatalf("CompleteSessionWithAI replay must return false: ok=%v err=%v", ok, err)
	}
	if ok, err := repo.TransitionStaleEvaluating(ctx, evalFB.SessionID, now.Add(-time.Second), now); err != nil || ok {
		t.Fatalf("fresh evaluating row must not transition: ok=%v err=%v", ok, err)
	}
	if ok, err := repo.CompleteSessionFallback(ctx, evalFB.SessionID, evalFB.AIJobID, now.Add(time.Second)); err != nil || !ok {
		t.Fatalf("CompleteSessionFallback expected true: ok=%v err=%v", ok, err)
	}
	if ok, err := repo.CompleteSessionFallback(ctx, evalFB.SessionID, evalFB.AIJobID, now.Add(2*time.Second)); err != nil || ok {
		t.Fatalf("CompleteSessionFallback replay must return false: ok=%v err=%v", ok, err)
	}
	if ok, err := repo.TransitionStaleEvaluating(ctx, evalNull.SessionID, now, now.Add(90*time.Second)); err != nil || !ok {
		t.Fatalf("stale evaluating row must transition: ok=%v err=%v", ok, err)
	}

	// 5. INC-010 Mandatory Gate: assert 0 server-side prepared statements across the pool connection!
	var preparedCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_prepared_statements`).Scan(&preparedCount); err != nil {
		t.Fatalf("query pg_prepared_statements: %v", err)
	}
	if preparedCount != 0 {
		t.Fatalf("INC-010 VIOLATION: expected 0 pg_prepared_statements, got %d", preparedCount)
	}
}
