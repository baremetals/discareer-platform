package application_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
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
