package ports

import (
	"context"

	"discareer.co.uk/assessment-service/internal/domain"
	"discareer.co.uk/events"
)

// AssessmentRepository persists dual-score assessment sessions and reads legacy fallback tables.
type AssessmentRepository interface {
	CreateSession(ctx context.Context, session domain.AssessmentSession) error
	GetLatestSessionByUserID(ctx context.Context, userID int64) (*domain.AssessmentSession, error)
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
