package application

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"discareer.co.uk/assessment-service/internal/domain"
	"discareer.co.uk/assessment-service/internal/ports"
	"discareer.co.uk/events"
)

const postCommitPublishTimeout = 2 * time.Second

// AssessmentService orchestrates career assessment reads, deterministic dual-score evaluation,
// persistence, legacy fallbacks, and post-commit async event publishing.
type AssessmentService struct {
	repo             ports.AssessmentRepository
	content          ports.AssessmentContentProvider
	users            ports.UserDirectory
	events           ports.EventPublisher
	aiEnqueuer       ports.AIJobEnqueuer
	aiEnabled        bool
	staleEvalTimeout time.Duration
	nowFn            func() time.Time
	newIDFn          func() string
	logger           *slog.Logger
}

// NewAssessmentService wires all outbound ports into the assessment application service.
func NewAssessmentService(
	repo ports.AssessmentRepository,
	content ports.AssessmentContentProvider,
	users ports.UserDirectory,
	eventPub ports.EventPublisher,
) *AssessmentService {
	return &AssessmentService{
		repo:             repo,
		content:          content,
		users:            users,
		events:           eventPub,
		staleEvalTimeout: domain.StaleEvaluatingTimeout,
		nowFn:            func() time.Time { return time.Now().UTC() },
		newIDFn:          newUUIDv4,
		logger:           slog.Default(),
	}
}

// WithAIEnrichment configures async Gemini Score 2 enrichment via ai-gateway.
func (s *AssessmentService) WithAIEnrichment(enabled bool, enqueuer ports.AIJobEnqueuer) *AssessmentService {
	s.aiEnabled = enabled
	s.aiEnqueuer = enqueuer
	return s
}

// WithStaleEvaluatingTimeout overrides the stale-evaluating auto-transition threshold.
func (s *AssessmentService) WithStaleEvaluatingTimeout(d time.Duration) *AssessmentService {
	if d > 0 {
		s.staleEvalTimeout = d
	}
	return s
}

// WithClock overrides the clock (for deterministic tests).
func (s *AssessmentService) WithClock(nowFn func() time.Time) *AssessmentService {
	if nowFn != nil {
		s.nowFn = nowFn
	}
	return s
}

// WithIDGenerator overrides session ID generation (for deterministic tests).
func (s *AssessmentService) WithIDGenerator(newIDFn func() string) *AssessmentService {
	if newIDFn != nil {
		s.newIDFn = newIDFn
	}
	return s
}

// GetQuestions returns the polarizing assessment questions catalog (Sanity CMS with static fallback).
func (s *AssessmentService) GetQuestions(ctx context.Context) ([]domain.AssessmentQuestion, error) {
	questions, err := s.content.GetAssessmentQuestions(ctx)
	if err != nil {
		return nil, err
	}
	if questions == nil {
		return []domain.AssessmentQuestion{}, nil
	}
	return questions, nil
}

// SubmitAssessment validates, deterministically scores (WorkStyleFit + heuristic TransitionReadiness),
// persists the session, and publishes best-effort post-commit events under a detached context.
func (s *AssessmentService) SubmitAssessment(
	ctx context.Context,
	firebaseID string,
	input domain.SubmitAssessmentInput,
) (*domain.AssessmentSession, error) {
	user, err := s.users.GetUserByFirebaseID(ctx, firebaseID)
	if err != nil {
		return nil, err
	}
	if err := domain.ValidateUserIDInt32(user.ID); err != nil {
		return nil, err
	}

	questions, err := s.content.GetAssessmentQuestions(ctx)
	if err != nil {
		return nil, err
	}
	if err := domain.ValidateSubmitInput(input, questions); err != nil {
		return nil, err
	}

	careerPaths, err := s.content.GetCareerPaths(ctx)
	if err != nil {
		return nil, err
	}

	normalizedAnswers := make([]domain.UserAnswerRecord, 0, len(input.Responses))
	normalizedInputs := make([]domain.UserAnswerInput, 0, len(input.Responses))
	for _, r := range input.Responses {
		qID := strings.TrimSpace(r.QuestionID)
		respText := strings.TrimSpace(r.SelectedResponseText)
		optKey := strings.TrimSpace(r.SelectedOptionKey)
		if optKey == "" {
			optKey = respText
		}
		normalizedAnswers = append(normalizedAnswers, domain.UserAnswerRecord{
			QuestionID:           qID,
			SelectedResponseText: respText,
			SelectedOptionKey:    optKey,
		})
		normalizedInputs = append(normalizedInputs, domain.UserAnswerInput{
			QuestionID:           qID,
			SelectedResponseText: respText,
			SelectedOptionKey:    optKey,
		})
	}

	selectedInterests := make([]string, 0, len(input.SelectedInterests))
	for _, item := range input.SelectedInterests {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			selectedInterests = append(selectedInterests, trimmed)
		}
	}
	selectedCareerPaths := make([]string, 0, len(input.SelectedCareerPaths))
	for _, item := range input.SelectedCareerPaths {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			selectedCareerPaths = append(selectedCareerPaths, trimmed)
		}
	}

	score1Matches := domain.EvaluateWorkStyleFit(
		normalizedInputs,
		questions,
		careerPaths,
		selectedCareerPaths,
		domain.DefaultTopN,
	)
	results := domain.GenerateFallbackReadiness(score1Matches)
	if results == nil {
		results = []domain.CareerMatchDualScore{}
	}

	now := s.nowFn().UTC()
	sessionID := s.newIDFn()
	effectiveFirebaseID := strings.TrimSpace(user.FirebaseID)
	if effectiveFirebaseID == "" {
		effectiveFirebaseID = strings.TrimSpace(firebaseID)
	}

	expectedSlugs := domain.TopExpectedSlugs(results)
	shouldEnqueueAI := s.aiEnabled && s.aiEnqueuer != nil && len(results) > 0 && len(expectedSlugs) > 0
	status := domain.StatusCompleted
	aiJobID := ""
	if shouldEnqueueAI {
		status = domain.StatusEvaluating
		aiJobID = domain.NewAIJobID()
	}

	session := domain.AssessmentSession{
		SessionID:           sessionID,
		UserID:              user.ID,
		FirebaseID:          effectiveFirebaseID,
		Status:              status,
		IsAIEnriched:        false,
		AIJobID:             aiJobID,
		SelectedInterests:   selectedInterests,
		SelectedCareerPaths: selectedCareerPaths,
		UserAnswers:         normalizedAnswers,
		Results:             results,
		CreatedAt:           now,
		UpdatedAt:           now,
	}

	if err := s.repo.CreateSession(ctx, session); err != nil {
		return nil, fmt.Errorf("%w: %v", domain.ErrDBFailure, err)
	}

	// Single shared 2s post-commit budget across all RabbitMQ publishes (MEDIUM-02).
	pubCtx, pubCancel := context.WithTimeout(context.WithoutCancel(ctx), postCommitPublishTimeout)
	defer pubCancel()

	brokerDown := false
	if s.events != nil {
		if err := s.events.PublishUserCompletionUpdated(pubCtx, events.UserCompletionUpdated{
			UserID:    user.ID,
			Flag:      domain.CompletionFlagAssessment,
			Completed: true,
		}); err != nil {
			brokerDown = true
			s.logger.Warn("failed to publish user.completion.updated after assessment commit",
				"sessionId", sessionID, "userId", user.ID, "err", err)
		}
	}

	if !shouldEnqueueAI {
		s.publishAssessmentCompleted(pubCtx, sessionID, effectiveFirebaseID, user.FirstName)
		return &session, nil
	}

	var enqueueErr error
	if !brokerDown {
		sysInstr, userPrompt, jsonSchema := domain.BuildScore2PromptAndSchema(session, questions)
		enqueueErr = s.aiEnqueuer.EnqueueScore2Job(pubCtx, domain.Score2JobInput{
			JobID: aiJobID, CorrelationID: sessionID, UserID: effectiveFirebaseID,
			SystemInstruction: sysInstr, UserPrompt: userPrompt, JSONSchema: jsonSchema,
		})
		if enqueueErr != nil {
			s.logger.Warn("failed to enqueue ai score 2 job", "sessionId", sessionID, "aiJobId", aiJobID, "err", enqueueErr)
		}
	}
	if brokerDown || enqueueErr != nil {
		// Fresh detached 2s DB context so an expired broker pubCtx never breaks Postgres fallback (NIT-01).
		dbCtx, dbCancel := context.WithTimeout(context.WithoutCancel(ctx), postCommitPublishTimeout)
		defer dbCancel()
		fbNow := s.nowFn().UTC()
		updated, fbErr := s.repo.CompleteSessionFallback(dbCtx, sessionID, aiJobID, fbNow)
		if fbErr != nil || !updated {
			s.logger.Warn("evaluating session fallback skipped or failed", "sessionId", sessionID, "updated", updated, "err", fbErr)
		} else {
			session.Status, session.UpdatedAt = domain.StatusCompleted, fbNow
			if !brokerDown {
				s.publishAssessmentCompleted(pubCtx, sessionID, effectiveFirebaseID, user.FirstName)
			}
		}
	}

	return &session, nil
}

// GetLatestAssessment returns the user's latest dual-score assessment session,
// falling back read-only to legacy user_responses when no assessment_sessions row exists.
func (s *AssessmentService) GetLatestAssessment(ctx context.Context, firebaseID string) (*domain.LatestAssessmentView, error) {
	user, err := s.users.GetUserByFirebaseID(ctx, firebaseID)
	if err != nil {
		return nil, err
	}
	if err := domain.ValidateUserIDInt32(user.ID); err != nil {
		return nil, err
	}

	session, err := s.repo.GetLatestSessionByUserID(ctx, user.ID)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", domain.ErrDBFailure, err)
	}
	if session != nil {
		session = s.reconcileStaleEvaluating(ctx, session, user.FirstName)
	}
	if session != nil {
		ensureSessionNonNilSlices(session)
		return &domain.LatestAssessmentView{Session: session}, nil
	}

	legacyResponses, err := s.repo.GetLatestLegacyResponses(ctx, user.ID)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", domain.ErrDBFailure, err)
	}
	if len(legacyResponses) > 0 {
		return &domain.LatestAssessmentView{
			LegacyUserID:    user.ID,
			LegacyResponses: legacyResponses,
		}, nil
	}

	return &domain.LatestAssessmentView{}, nil
}

// GetUserCareerPaths returns the user's latest career path matches from assessment_sessions,
// falling back read-only to legacy user_career_path_scores enriched via CMS catalog metadata.
func (s *AssessmentService) GetUserCareerPaths(ctx context.Context, firebaseID string, sendAll bool) (*domain.UserCareerPathsView, error) {
	user, err := s.users.GetUserByFirebaseID(ctx, firebaseID)
	if err != nil {
		return nil, err
	}
	if err := domain.ValidateUserIDInt32(user.ID); err != nil {
		return nil, err
	}

	session, err := s.repo.GetLatestSessionByUserID(ctx, user.ID)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", domain.ErrDBFailure, err)
	}
	if session != nil {
		session = s.reconcileStaleEvaluating(ctx, session, user.FirstName)
	}
	if session != nil {
		ensureSessionNonNilSlices(session)
		return &domain.UserCareerPathsView{
			Session:          session,
			RecommendedPaths: domain.BuildRecommendedPathAliases(session.Results, sendAll),
		}, nil
	}

	sessionID, scores, err := s.repo.GetLatestLegacyCareerScores(ctx, user.ID)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", domain.ErrDBFailure, err)
	}
	if len(scores) > 0 {
		catalog, err := s.content.GetCareerPaths(ctx)
		if err != nil {
			// Content provider already falls back internally; treat unexpected error gracefully.
			s.logger.Warn("failed to fetch career path catalog for legacy fallback enrichment", "err", err)
			catalog = nil
		}
		legacyResult := domain.BuildLegacyMatchingResult(sessionID, scores, catalog, sendAll)
		return &domain.UserCareerPathsView{LegacyResult: legacyResult}, nil
	}

	return &domain.UserCareerPathsView{}, nil
}

// HandleAIJobCompleted validates and merges Score 2 AI enrichment into an evaluating session.
func (s *AssessmentService) HandleAIJobCompleted(ctx context.Context, res domain.AIJobResult) error {
	session, jobID, sessionID, err := s.loadEvaluatingSession(ctx, res.CallerService, res.TaskName, res.JobID, res.CorrelationID)
	if err != nil || session == nil {
		return err
	}

	slugs := domain.TopExpectedSlugs(session.Results)
	expected := make(map[string]struct{}, len(slugs))
	for _, sl := range slugs {
		expected[sl] = struct{}{}
	}

	evals, valErr := domain.ValidateAndParseScore2Output(res.Output, expected)
	if valErr != nil {
		s.logger.Warn("invalid ai score 2 output; falling back to heuristic readiness",
			"sessionId", sessionID, "aiJobId", jobID, "err", valErr)
		return s.completeWithFallback(ctx, session, jobID)
	}

	merged := domain.MergeAIEnrichment(session.Results, evals)
	updated, err := s.repo.CompleteSessionWithAI(ctx, sessionID, jobID, merged, s.nowFn().UTC())
	if err != nil {
		return fmt.Errorf("%w: %v", domain.ErrDBFailure, err)
	}
	if updated {
		s.emitAsyncAssessmentCompleted(ctx, sessionID, session.FirebaseID)
	}
	return nil
}

// HandleAIJobFailed transitions an evaluating session to completed with heuristic fallback scores.
func (s *AssessmentService) HandleAIJobFailed(ctx context.Context, fail domain.AIJobFailure) error {
	session, jobID, _, err := s.loadEvaluatingSession(ctx, fail.CallerService, fail.TaskName, fail.JobID, fail.CorrelationID)
	if err != nil || session == nil {
		return err
	}
	return s.completeWithFallback(ctx, session, jobID)
}

func (s *AssessmentService) loadEvaluatingSession(ctx context.Context, caller, task, rawJobID, rawCorrID string) (*domain.AssessmentSession, string, string, error) {
	jobID := strings.TrimSpace(rawJobID)
	sessionID := strings.TrimSpace(rawCorrID)
	if strings.TrimSpace(caller) != domain.CallerServiceName ||
		strings.TrimSpace(task) != domain.TaskScore2Enrichment ||
		jobID == "" || sessionID == "" {
		return nil, "", "", fmt.Errorf("%w: invalid ai event metadata", domain.ErrPermanentFailure)
	}
	session, err := s.repo.GetSessionByID(ctx, sessionID)
	if err != nil {
		return nil, "", "", fmt.Errorf("%w: %v", domain.ErrDBFailure, err)
	}
	if session == nil || session.Status != domain.StatusEvaluating || session.AIJobID == "" || session.AIJobID != jobID {
		return nil, "", "", nil
	}
	return session, jobID, sessionID, nil
}

func (s *AssessmentService) completeWithFallback(ctx context.Context, session *domain.AssessmentSession, jobID string) error {
	updated, err := s.repo.CompleteSessionFallback(ctx, session.SessionID, jobID, s.nowFn().UTC())
	if err != nil {
		return fmt.Errorf("%w: %v", domain.ErrDBFailure, err)
	}
	if updated {
		s.emitAsyncAssessmentCompleted(ctx, session.SessionID, session.FirebaseID)
	}
	return nil
}

func (s *AssessmentService) reconcileStaleEvaluating(ctx context.Context, session *domain.AssessmentSession, firstName string) *domain.AssessmentSession {
	if session == nil || session.Status != domain.StatusEvaluating {
		return session
	}
	now := s.nowFn().UTC()
	staleBefore := now.Add(-s.staleEvalTimeout)
	if session.UpdatedAt.After(staleBefore) {
		return session
	}

	updated, err := s.repo.TransitionStaleEvaluating(ctx, session.SessionID, staleBefore, now)
	if err != nil {
		s.logger.Warn("failed to transition stale evaluating session", "sessionId", session.SessionID, "err", err)
		return session
	}
	if updated {
		session.Status = domain.StatusCompleted
		session.IsAIEnriched = false
		session.UpdatedAt = now
		pubCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), postCommitPublishTimeout)
		defer cancel()
		s.publishAssessmentCompleted(pubCtx, session.SessionID, session.FirebaseID, firstName)
		return session
	}

	fresh, getErr := s.repo.GetSessionByID(ctx, session.SessionID)
	if getErr != nil {
		s.logger.Warn("failed to re-read session after stale transition race", "sessionId", session.SessionID, "err", getErr)
		return session
	}
	return fresh
}

func (s *AssessmentService) emitAsyncAssessmentCompleted(ctx context.Context, sessionID, firebaseID string) {
	pubCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), postCommitPublishTimeout)
	defer cancel()
	firstName := "User"
	if s.users != nil && strings.TrimSpace(firebaseID) != "" {
		if user, err := s.users.GetUserByFirebaseID(pubCtx, firebaseID); err == nil && user != nil {
			if trimmed := strings.TrimSpace(user.FirstName); trimmed != "" {
				firstName = trimmed
			}
		}
	}
	s.publishAssessmentCompleted(pubCtx, sessionID, firebaseID, firstName)
}

func (s *AssessmentService) publishAssessmentCompleted(ctx context.Context, sessionID, firebaseID, firstName string) {
	if s.events == nil {
		return
	}
	name := strings.TrimSpace(firstName)
	if name == "" {
		name = "User"
	}
	if err := s.events.PublishInAppNotificationRequested(ctx, events.InAppNotificationRequested{
		TemplateKey:         domain.TemplateAssessmentCompleted,
		RecipientFirebaseID: firebaseID,
		Variables:           map[string]string{"first_name": name},
		RelatedItemID:       sessionID,
		RelatedItemType:     "assessment",
		IdempotencyKey:      domain.TemplateAssessmentCompleted + ":" + sessionID,
	}); err != nil {
		s.logger.Warn("failed to publish notifications.in_app.requested",
			"sessionId", sessionID, "firebaseId", firebaseID, "err", err)
	}
}

func ensureSessionNonNilSlices(s *domain.AssessmentSession) {
	if s.SelectedInterests == nil {
		s.SelectedInterests = []string{}
	}
	if s.SelectedCareerPaths == nil {
		s.SelectedCareerPaths = []string{}
	}
	if s.UserAnswers == nil {
		s.UserAnswers = []domain.UserAnswerRecord{}
	}
	if s.Results == nil {
		s.Results = []domain.CareerMatchDualScore{}
	}
	for i := range s.Results {
		if s.Results[i].CoreCompetencies == nil {
			s.Results[i].CoreCompetencies = []string{}
		}
		if s.Results[i].InherentStrengths == nil {
			s.Results[i].InherentStrengths = []string{}
		}
		if s.Results[i].WorkStyleGaps == nil {
			s.Results[i].WorkStyleGaps = []string{}
		}
		if s.Results[i].BridgeRoadmap == nil {
			s.Results[i].BridgeRoadmap = []domain.BridgeRoadmapAction{}
		}
	}
}

func newUUIDv4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
