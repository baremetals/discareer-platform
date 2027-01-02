package ports

import (
	"context"
	"time"

	"discareer.co.uk/assessment-service/internal/domain"
	"discareer.co.uk/events"
)

// AssessmentRepository persists dual-score assessment sessions and reads legacy fallback tables.
type AssessmentRepository interface {
	CreateSession(ctx context.Context, session domain.AssessmentSession) error
	GetLatestSessionByUserID(ctx context.Context, userID int64) (*domain.AssessmentSession, error)
	GetSessionByID(ctx context.Context, sessionID string) (*domain.AssessmentSession, error)
	CompleteSessionWithAI(ctx context.Context, sessionID, aiJobID string, results []domain.CareerMatchDualScore, updatedAt time.Time) (bool, error)
	CompleteSessionFallback(ctx context.Context, sessionID, aiJobID string, updatedAt time.Time) (bool, error)
	TransitionStaleEvaluating(ctx context.Context, sessionID string, staleBefore, updatedAt time.Time) (bool, error)
	GetLatestLegacyResponses(ctx context.Context, userID int64) ([]domain.LegacyUserResponse, error)
	GetLatestLegacyCareerScores(ctx context.Context, userID int64) (string, []domain.LegacyCareerPathScore, error)
}

// AssessmentContentProvider supplies polarizing questions and career path ideal trait profiles.
type AssessmentContentProvider interface {
	GetAssessmentQuestions(ctx context.Context) ([]domain.AssessmentQuestion, error)
	GetCareerPaths(ctx context.Context) ([]domain.CareerPathProfile, error)
}

// UserDirectory resolves callers from Envoy-verified Firebase UID via core-api gRPC.
type UserDirectory interface {
	GetUserByFirebaseID(ctx context.Context, firebaseID string) (*domain.UserRef, error)
}

// EventPublisher emits post-commit async domain events over the broker-agnostic event bus.
type EventPublisher interface {
	PublishUserCompletionUpdated(ctx context.Context, evt events.UserCompletionUpdated) error
	PublishInAppNotificationRequested(ctx context.Context, evt events.InAppNotificationRequested) error
}

// AIJobEnqueuer publishes async Score 2 AI enrichment jobs to ai-gateway.
type AIJobEnqueuer interface {
	EnqueueScore2Job(ctx context.Context, job domain.Score2JobInput) error
}
