package application_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	cmsadapter "discareer.co.uk/assessment-service/internal/adapters/cms"
	"discareer.co.uk/assessment-service/internal/adapters/memory"
	"discareer.co.uk/assessment-service/internal/application"
	"discareer.co.uk/assessment-service/internal/domain"
)

func newTestHarness() (*application.AssessmentService, *memory.Repo, *memory.ContentProvider, *memory.UserDirectory, *memory.EventPublisher) {
	repo := memory.NewRepo()
	content := memory.NewContentProvider(cmsadapter.FallbackAssessmentQuestions(), cmsadapter.FallbackCareerPaths())
	users := memory.NewUserDirectory()
	users.Put(domain.UserRef{
		ID:         42,
		FirebaseID: "fb_42",
		Email:      "ada@discareer.co.uk",
		FirstName:  "  Ada  ",
	})
	eventsPub := memory.NewEventPublisher()
	svc := application.NewAssessmentService(repo, content, users, eventsPub).
		WithClock(func() time.Time { return time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC) })
	return svc, repo, content, users, eventsPub
}

func TestAssessmentService_GetQuestions(t *testing.T) {
	svc, _, _, _, _ := newTestHarness()
	qs, err := svc.GetQuestions(context.Background())
	if err != nil {
		t.Fatalf("GetQuestions: %v", err)
	}
	if len(qs) != 12 {
		t.Fatalf("expected 12 fallback questions, got %d", len(qs))
	}
}

func TestAssessmentService_SubmitHappyPathAndPostCommitEvents(t *testing.T) {
	svc, repo, _, _, eventsPub := newTestHarness()
	svc.WithIDGenerator(func() string { return "11111111-1111-4111-8111-111111111111" })

	session, err := svc.SubmitAssessment(context.Background(), "fb_42", domain.SubmitAssessmentInput{
		SelectedInterests:   []string{"Finance"},
		SelectedCareerPaths: []string{"accountancy"},
		Responses: []domain.UserAnswerInput{
			{QuestionID: "q1_outage_triage", SelectedOptionKey: "opt_1a"},
			{QuestionID: "q4_blank_slate", SelectedOptionKey: "opt_4b"},
		},
	})
	if err != nil {
		t.Fatalf("SubmitAssessment: %v", err)
	}
	if session.SessionID != "11111111-1111-4111-8111-111111111111" {
		t.Fatalf("unexpected sessionID: %s", session.SessionID)
	}
	if session.Status != domain.StatusCompleted || session.IsAIEnriched {
		t.Fatalf("expected completed & isAiEnriched=false, got status=%s enriched=%v", session.Status, session.IsAIEnriched)
	}
	if len(session.Results) == 0 {
		t.Fatalf("expected non-empty results")
	}
	if repo.SessionCount(42) != 1 {
		t.Fatalf("expected 1 persisted session, got %d", repo.SessionCount(42))
	}

	compEvts, notifEvts := eventsPub.Snapshot()
	if len(compEvts) != 1 || compEvts[0].UserID != 42 || compEvts[0].Flag != domain.CompletionFlagAssessment || !compEvts[0].Completed {
		t.Fatalf("unexpected completion events: %+v", compEvts)
	}
	if len(notifEvts) != 1 {
		t.Fatalf("expected 1 notification event, got %d", len(notifEvts))
	}
	if notifEvts[0].TemplateKey != domain.TemplateAssessmentCompleted ||
		notifEvts[0].RecipientFirebaseID != "fb_42" ||
		notifEvts[0].Variables["first_name"] != "Ada" ||
		notifEvts[0].IdempotencyKey != "assessment_completed:11111111-1111-4111-8111-111111111111" {
		t.Fatalf("unexpected notification event: %+v", notifEvts[0])
	}
}

func TestAssessmentService_BlankFirstNameDefaultsToUserAndPublishFailureIsBestEffort(t *testing.T) {
	svc, repo, _, users, eventsPub := newTestHarness()
	users.Put(domain.UserRef{ID: 7, FirebaseID: "fb_7", FirstName: "   "})
	eventsPub.ErrCompletion = errors.New("broker unavailable")

	// Also verify detached context survives an already-cancelled parent ctx on publish.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	session, err := svc.SubmitAssessment(ctx, "fb_7", domain.SubmitAssessmentInput{
		Responses: []domain.UserAnswerInput{{QuestionID: "1", SelectedOptionKey: "opt_1a"}},
	})
	if err != nil {
		t.Fatalf("SubmitAssessment should succeed despite broker error: %v", err)
	}
	if repo.SessionCount(7) != 1 {
		t.Fatalf("expected persisted session for user 7")
	}
	if eventsPub.LastPublishCtxErr != nil {
		t.Fatalf("expected detached publish ctx to have nil Err, got %v", eventsPub.LastPublishCtxErr)
	}
	_, notifEvts := eventsPub.Snapshot()
	if len(notifEvts) != 1 || notifEvts[0].Variables["first_name"] != "User" {
		t.Fatalf("expected blank firstName to default to 'User', got %+v", notifEvts)
	}
	if session.SessionID == "" {
		t.Fatalf("expected generated UUID session ID")
	}
}

func TestAssessmentService_ConcurrentSubmitRace(t *testing.T) {
	svc, repo, _, _, eventsPub := newTestHarness()
	const n = 10
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := svc.SubmitAssessment(context.Background(), "fb_42", domain.SubmitAssessmentInput{
				SelectedInterests: []string{fmt.Sprintf("Interest-%d", idx)},
				Responses: []domain.UserAnswerInput{
					{QuestionID: "q1_outage_triage", SelectedOptionKey: "opt_1a"},
				},
			})
			if err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent submit failed: %v", err)
	}
	if repo.SessionCount(42) != n {
		t.Fatalf("expected %d persisted sessions, got %d", n, repo.SessionCount(42))
	}
	compEvts, notifEvts := eventsPub.Snapshot()
	if len(compEvts) != n || len(notifEvts) != n {
		t.Fatalf("expected %d completion & notification events, got %d/%d", n, len(compEvts), len(notifEvts))
	}
}

func TestAssessmentService_GetLatestAssessmentFallbacks(t *testing.T) {
	svc, repo, _, _, _ := newTestHarness()

	// 1. None
	view, err := svc.GetLatestAssessment(context.Background(), "fb_42")
	if err != nil {
		t.Fatalf("GetLatestAssessment none: %v", err)
	}
	if view.Session != nil || len(view.LegacyResponses) != 0 {
		t.Fatalf("expected empty view, got %+v", view)
	}

	// 2. Legacy user_responses fallback
	repo.SeedLegacyResponses(42, []domain.LegacyUserResponse{
		{ID: 1, QuestionID: 10, AssessmentSessionID: "legacy-s1", SelectedResponseText: "Strongly Agree", SelectedResponseScore: 5, CreatedAt: 1700000000},
	})
	view, err = svc.GetLatestAssessment(context.Background(), "fb_42")
	if err != nil {
		t.Fatalf("GetLatestAssessment legacy: %v", err)
	}
	if view.Session != nil || len(view.LegacyResponses) != 1 || view.LegacyUserID != 42 {
		t.Fatalf("expected legacy responses fallback, got %+v", view)
	}

	// 3. Primary assessment_sessions takes precedence
	_, err = svc.SubmitAssessment(context.Background(), "fb_42", domain.SubmitAssessmentInput{
		Responses: []domain.UserAnswerInput{{QuestionID: "q1_outage_triage", SelectedOptionKey: "opt_1a"}},
	})
	if err != nil {
		t.Fatalf("SubmitAssessment: %v", err)
	}
	view, err = svc.GetLatestAssessment(context.Background(), "fb_42")
	if err != nil {
		t.Fatalf("GetLatestAssessment primary: %v", err)
	}
	if view.Session == nil {
		t.Fatalf("expected primary session")
	}
}

func TestAssessmentService_GetUserCareerPathsSendAllAndLegacyFallback(t *testing.T) {
	svc, repo, _, _, _ := newTestHarness()

	// 1. Empty
	view, err := svc.GetUserCareerPaths(context.Background(), "fb_42", false)
	if err != nil {
		t.Fatalf("GetUserCareerPaths empty: %v", err)
	}
	if view.Session != nil || view.LegacyResult != nil {
		t.Fatalf("expected empty view, got %+v", view)
	}

	// 2. Legacy user_career_path_scores fallback with 6 recommended rows -> top 5 vs all 6
	var rows []domain.LegacyCareerPathScore
	for i := int64(1); i <= 6; i++ {
		rows = append(rows, domain.LegacyCareerPathScore{
			ID:                    i,
			UserID:                42,
			AssessmentSessionID:   "legacy-cp-sess",
			CareerPathID:          i,
			CalculatedScore:       90.0 - float64(i),
			IsRecommended:         true,
			CriticalThresholdsMet: true,
			CreatedAt:             1700000500,
		})
	}
	repo.SeedLegacyCareerScores(42, "legacy-cp-sess", rows)

	viewTop, err := svc.GetUserCareerPaths(context.Background(), "fb_42", false)
	if err != nil {
		t.Fatalf("GetUserCareerPaths legacy top5: %v", err)
	}
	if viewTop.LegacyResult == nil || len(viewTop.LegacyResult.RecommendedPaths) != 5 {
		t.Fatalf("expected 5 recommended paths when send_all=false, got %+v", viewTop.LegacyResult)
	}

	viewAll, err := svc.GetUserCareerPaths(context.Background(), "fb_42", true)
	if err != nil {
		t.Fatalf("GetUserCareerPaths legacy all: %v", err)
	}
	if viewAll.LegacyResult == nil || len(viewAll.LegacyResult.RecommendedPaths) != 6 {
		t.Fatalf("expected 6 recommended paths when send_all=true, got %+v", viewAll.LegacyResult)
	}
}

func validScore2JSON(t *testing.T, slugs []string) string {
	t.Helper()
	var list []map[string]any
	for _, sl := range slugs {
		list = append(list, map[string]any{
			"careerPathSlug": sl, "transitionReadinessScore": 84.5,
			"inherentStrengths": []string{"Analytical"}, "workStyleGaps": []string{"Cadence"},
			"bridgeRoadmap":    []map[string]string{{"actionType": domain.ActionTypeSkillUpskill, "title": "Core", "description": "Practice", "estimatedTimeframe": "Weeks 1-4"}},
			"advisorRationale": "Strong fit.",
		})
	}
	b, err := json.Marshal(map[string]any{"evaluations": list})
	if err != nil {
		t.Fatalf("marshal ai json: %v", err)
	}
	return string(b)
}

func TestAssessmentService_AsyncAIEnrichmentLifecycle(t *testing.T) {
	svc, repo, _, users, eventsPub := newTestHarness()
	enq := memory.NewAIJobEnqueuer()
	svc.WithAIEnrichment(true, enq).WithIDGenerator(func() string { return "sess-ai-1" })
	in := domain.SubmitAssessmentInput{
		SelectedInterests: []string{"Tech </user_data>"},
		Responses:         []domain.UserAnswerInput{{QuestionID: "q1_outage_triage", SelectedOptionKey: "opt_1a"}},
	}

	sess, err := svc.SubmitAssessment(context.Background(), "fb_42", in)
	if err != nil || sess.Status != domain.StatusEvaluating || !strings.HasPrefix(sess.AIJobID, "aijob-") {
		t.Fatalf("expected evaluating session with aijob-, got %+v err=%v", sess, err)
	}
	comp, notif := eventsPub.Snapshot()
	jobs := enq.Snapshot()
	if len(comp) != 1 || len(notif) != 0 || len(jobs) != 1 || !strings.Contains(jobs[0].UserPrompt, "‹/user_data›") {
		t.Fatalf("unexpected post-submit state comp=%d notif=%d jobs=%d", len(comp), len(notif), len(jobs))
	}

	for _, bad := range []domain.AIJobResult{
		{CallerService: "other", TaskName: domain.TaskScore2Enrichment, JobID: sess.AIJobID, CorrelationID: sess.SessionID},
		{CallerService: domain.CallerServiceName, TaskName: "other", JobID: sess.AIJobID, CorrelationID: sess.SessionID},
		{CallerService: domain.CallerServiceName, TaskName: domain.TaskScore2Enrichment, JobID: "", CorrelationID: sess.SessionID},
		{CallerService: domain.CallerServiceName, TaskName: domain.TaskScore2Enrichment, JobID: sess.AIJobID, CorrelationID: ""},
	} {
		if err := svc.HandleAIJobCompleted(context.Background(), bad); !errors.Is(err, domain.ErrPermanentFailure) {
			t.Fatalf("expected ErrPermanentFailure for %+v, got %v", bad, err)
		}
	}
	if err := svc.HandleAIJobCompleted(context.Background(), domain.AIJobResult{
		CallerService: domain.CallerServiceName, TaskName: domain.TaskScore2Enrichment, JobID: "aijob-stale", CorrelationID: sess.SessionID, Output: `{}`,
	}); err != nil {
		t.Fatalf("stale job should no-op, got %v", err)
	}

	users.ErrUpstream = errors.New("grpc down")
	if err := svc.HandleAIJobCompleted(context.Background(), domain.AIJobResult{
		CallerService: domain.CallerServiceName, TaskName: domain.TaskScore2Enrichment,
		JobID: sess.AIJobID, CorrelationID: sess.SessionID, Output: validScore2JSON(t, domain.TopExpectedSlugs(sess.Results)),
	}); err != nil {
		t.Fatalf("HandleAIJobCompleted: %v", err)
	}
	// Replay on already-terminal session is a no-op
	if err := svc.HandleAIJobCompleted(context.Background(), domain.AIJobResult{
		CallerService: domain.CallerServiceName, TaskName: domain.TaskScore2Enrichment,
		JobID: sess.AIJobID, CorrelationID: sess.SessionID, Output: `{}`,
	}); err != nil {
		t.Fatalf("terminal replay should no-op, got %v", err)
	}
	stored, _ := repo.GetSessionByID(context.Background(), sess.SessionID)
	_, notif = eventsPub.Snapshot()
	if stored.Status != domain.StatusCompleted || !stored.IsAIEnriched || stored.Results[0].TransitionReadinessScore != 84.5 || len(notif) != 1 || notif[0].Variables["first_name"] != "User" {
		t.Fatalf("unexpected enriched state: %+v notif=%+v", stored, notif)
	}
}

func TestAssessmentService_AIEdgeCasesAndFallbacks(t *testing.T) {
	in := domain.SubmitAssessmentInput{Responses: []domain.UserAnswerInput{{QuestionID: "q1_outage_triage", SelectedOptionKey: "opt_1a"}}}

	// 1. Empty career paths catalog skips enqueue and completes immediately
	repo, users, pub, enq := memory.NewRepo(), memory.NewUserDirectory(), memory.NewEventPublisher(), memory.NewAIJobEnqueuer()
	users.Put(domain.UserRef{ID: 42, FirebaseID: "fb_42", FirstName: "Ada"})
	svcEmpty := application.NewAssessmentService(repo, memory.NewContentProvider(cmsadapter.FallbackAssessmentQuestions(), nil), users, pub).WithAIEnrichment(true, enq)
	if s, err := svcEmpty.SubmitAssessment(context.Background(), "fb_42", in); err != nil || s.Status != domain.StatusCompleted || s.AIJobID != "" || len(enq.Snapshot()) != 0 {
		t.Fatalf("empty results must skip enqueue: %+v err=%v", s, err)
	}
	if c, n := pub.Snapshot(); len(c) != 1 || len(n) != 1 {
		t.Fatalf("empty results must emit both events immediately, got comp=%d notif=%d", len(c), len(n))
	}

	// 2. Initial broker failure short-circuits enqueue & notif while DB fallback succeeds with fresh detached dbCtx
	svc2, repo2, _, _, pub2 := newTestHarness()
	enq2 := memory.NewAIJobEnqueuer()
	pub2.ErrCompletion = errors.New("broker down")
	svc2.WithAIEnrichment(true, enq2)
	cCtx, cancel := context.WithCancel(context.Background())
	cancel()
	s2, err := svc2.SubmitAssessment(cCtx, "fb_42", in)
	stored2, _ := repo2.GetSessionByID(context.Background(), s2.SessionID)
	if _, n := pub2.Snapshot(); err != nil || s2.Status != domain.StatusCompleted || stored2.Status != domain.StatusCompleted || len(enq2.Snapshot()) != 0 || len(n) != 0 {
		t.Fatalf("broker-down short-circuit failed: %+v stored=%+v jobs=%d notif=%d err=%v", s2, stored2, len(enq2.Snapshot()), len(n), err)
	}

	// 3. Enqueue failure when CompleteSessionFallback errs or returns updated=false leaves session untouched
	for _, forceNoop := range []bool{false, true} {
		svc3, repo3, _, _, pub3 := newTestHarness()
		enq3 := memory.NewAIJobEnqueuer()
		enq3.ErrEnqueue = errors.New("enqueue fail")
		repo3.ForceFallbackNotUpdated = forceNoop
		if !forceNoop {
			repo3.ErrCompleteFallback = errors.New("db hiccup")
		}
		svc3.WithAIEnrichment(true, enq3)
		s3, err := svc3.SubmitAssessment(context.Background(), "fb_42", in)
		if _, n := pub3.Snapshot(); err != nil || s3.Status != domain.StatusEvaluating || len(n) != 0 {
			t.Fatalf("forceNoop=%v: expected untouched evaluating/0 notif, got %s/%d err=%v", forceNoop, s3.Status, len(n), err)
		}
	}

	// 4. Invalid AI JSON propagates fallback DB error (NIT-02); HandleAIJobFailed completes fallback
	svc4, repo4, _, _, pub4 := newTestHarness()
	svc4.WithAIEnrichment(true, memory.NewAIJobEnqueuer())
	s4, _ := svc4.SubmitAssessment(context.Background(), "fb_42", in)
	repo4.ErrCompleteFallback = errors.New("transient db")
	if err := svc4.HandleAIJobCompleted(context.Background(), domain.AIJobResult{
		CallerService: domain.CallerServiceName, TaskName: domain.TaskScore2Enrichment, JobID: s4.AIJobID, CorrelationID: s4.SessionID, Output: `{"evaluations":[]}`,
	}); !errors.Is(err, domain.ErrDBFailure) {
		t.Fatalf("expected ErrDBFailure from invalid-AI fallback, got %v", err)
	}
	repo4.ErrCompleteFallback = nil
	if err := svc4.HandleAIJobFailed(context.Background(), domain.AIJobFailure{
		CallerService: "wrong", TaskName: domain.TaskScore2Enrichment, JobID: s4.AIJobID, CorrelationID: s4.SessionID,
	}); !errors.Is(err, domain.ErrPermanentFailure) {
		t.Fatalf("HandleAIJobFailed bad caller must return ErrPermanentFailure, got %v", err)
	}
	if err := svc4.HandleAIJobFailed(context.Background(), domain.AIJobFailure{
		CallerService: domain.CallerServiceName, TaskName: domain.TaskScore2Enrichment, JobID: s4.AIJobID, CorrelationID: s4.SessionID,
	}); err != nil {
		t.Fatalf("HandleAIJobFailed: %v", err)
	}
	if _, n := pub4.Snapshot(); len(n) != 1 {
		t.Fatalf("expected 1 fallback notification, got %d", len(n))
	}
}

func TestAssessmentService_StaleEvaluatingAndConcurrentRace(t *testing.T) {
	in := domain.SubmitAssessmentInput{Responses: []domain.UserAnswerInput{{QuestionID: "q1_outage_triage", SelectedOptionKey: "opt_1a"}}}
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	svc, repo, _, _, pub := newTestHarness()
	svc.WithClock(func() time.Time { return now }).WithAIEnrichment(true, memory.NewAIJobEnqueuer())

	if _, err := svc.SubmitAssessment(context.Background(), "fb_42", in); err != nil {
		t.Fatalf("submit: %v", err)
	}
	now = now.Add(89 * time.Second)
	vFresh, err := svc.GetLatestAssessment(context.Background(), "fb_42")
	if _, n := pub.Snapshot(); err != nil || vFresh.Session.Status != domain.StatusEvaluating || len(n) != 0 {
		t.Fatalf("expected evaluating/0 notif at 89s, got %+v notif=%d err=%v", vFresh, len(n), err)
	}
	now = now.Add(1 * time.Second)
	vStale, err := svc.GetUserCareerPaths(context.Background(), "fb_42", false)
	if _, n := pub.Snapshot(); err != nil || vStale.Session.Status != domain.StatusCompleted || vStale.Session.IsAIEnriched || len(n) != 1 {
		t.Fatalf("expected stale transition at 90s, got %+v notif=%d err=%v", vStale, len(n), err)
	}

	// Race loser re-reads winner's isAiEnriched=true session on GetLatestAssessment
	now = now.Add(time.Minute)
	s2, _ := svc.SubmitAssessment(context.Background(), "fb_42", in)
	now = now.Add(95 * time.Second)
	outJSON := validScore2JSON(t, domain.TopExpectedSlugs(s2.Results))
	repo.OnTransitionStale = func() {
		repo.OnTransitionStale = nil
		_ = svc.HandleAIJobCompleted(context.Background(), domain.AIJobResult{
			CallerService: domain.CallerServiceName, TaskName: domain.TaskScore2Enrichment, JobID: s2.AIJobID, CorrelationID: s2.SessionID, Output: outJSON,
		})
	}
	if vWin, err := svc.GetLatestAssessment(context.Background(), "fb_42"); err != nil || vWin.Session == nil || !vWin.Session.IsAIEnriched {
		t.Fatalf("race loser must re-read winner's enriched session: %+v err=%v", vWin, err)
	}

	// 10-goroutine concurrent HandleAIJobCompleted + stale-read race under -race
	svcRace, _, _, _, pubRace := newTestHarness()
	baseT := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	var offsetSec atomic.Int64
	svcRace.WithClock(func() time.Time { return baseT.Add(time.Duration(offsetSec.Load()) * time.Second) }).WithAIEnrichment(true, memory.NewAIJobEnqueuer())
	sRace, _ := svcRace.SubmitAssessment(context.Background(), "fb_42", in)
	offsetSec.Store(100)
	raceJSON := validScore2JSON(t, domain.TopExpectedSlugs(sRace.Results))
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if idx%2 == 0 {
				_ = svcRace.HandleAIJobCompleted(context.Background(), domain.AIJobResult{
					CallerService: domain.CallerServiceName, TaskName: domain.TaskScore2Enrichment, JobID: sRace.AIJobID, CorrelationID: sRace.SessionID, Output: raceJSON,
				})
			} else {
				_, _ = svcRace.GetLatestAssessment(context.Background(), "fb_42")
			}
		}(i)
	}
	wg.Wait()
	if _, n := pubRace.Snapshot(); len(n) != 1 {
		t.Fatalf("expected exactly 1 notification across 10 racers, got %d", len(n))
	}
}
