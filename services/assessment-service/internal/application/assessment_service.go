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
	repo    ports.AssessmentRepository
	content ports.AssessmentContentProvider
	users   ports.UserDirectory
	events  ports.EventPublisher
	nowFn   func() time.Time
	newIDFn func() string
	logger  *slog.Logger
}

// NewAssessmentService wires all outbound ports into the assessment application service.
func NewAssessmentService(
	repo ports.AssessmentRepository,
	content ports.AssessmentContentProvider,
	users ports.UserDirectory,
	eventPub ports.EventPublisher,
) *AssessmentService {
	return &AssessmentService{
		repo:    repo,
		content: content,
		users:   users,
		events:  eventPub,
		nowFn:   func() time.Time { return time.Now().UTC() },
		newIDFn: newUUIDv4,
		logger:  slog.Default(),
	}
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

	session := domain.AssessmentSession{
		SessionID:           sessionID,
		UserID:              user.ID,
		FirebaseID:          effectiveFirebaseID,
		Status:              domain.StatusCompleted,
		IsAIEnriched:        false,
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

	// Best-effort post-commit async events using detached context (Appraisal #11).
	if s.events != nil {
		pubCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), postCommitPublishTimeout)
		defer cancel()

		if err := s.events.PublishUserCompletionUpdated(pubCtx, events.UserCompletionUpdated{
			UserID:    user.ID,
			Flag:      domain.CompletionFlagAssessment,
			Completed: true,
		}); err != nil {
			s.logger.Warn("failed to publish user.completion.updated after assessment commit",
				"sessionId", sessionID, "userId", user.ID, "err", err)
		}

		firstName := strings.TrimSpace(user.FirstName)
		if firstName == "" {
			firstName = "User"
		}
		if err := s.events.PublishInAppNotificationRequested(pubCtx, events.InAppNotificationRequested{
			TemplateKey:         domain.TemplateAssessmentCompleted,
			RecipientFirebaseID: effectiveFirebaseID,
			Variables: map[string]string{
				"first_name": firstName,
			},
			RelatedItemID:   sessionID,
			RelatedItemType: "assessment",
			IdempotencyKey:  domain.TemplateAssessmentCompleted + ":" + sessionID,
		}); err != nil {
			s.logger.Warn("failed to publish notifications.in_app.requested after assessment commit",
				"sessionId", sessionID, "firebaseId", effectiveFirebaseID, "err", err)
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
