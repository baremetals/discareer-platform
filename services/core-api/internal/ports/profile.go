package ports

import (
	"context"

	"discareer.co.uk/core-api/internal/domain"
)

type ProfileRepository interface {
	GetByUserID(ctx context.Context, userID int64) (*domain.UserProfile, error)
	Create(ctx context.Context, userID int64, profile *domain.UserProfile, actor string, nowUnix int64) (*domain.UserProfile, error)
	Update(ctx context.Context, userID int64, profile *domain.UserProfile, actor string, nowUnix int64) (*domain.UserProfile, error)
	GetAutofillData(ctx context.Context, firebaseID string) (*domain.User, *domain.UserProfile, []domain.CVVersion, error)
	UpdateAutofillMetadata(ctx context.Context, userID int64, patch domain.AutofillPreferencesPatch, nowUnix int64) error
}

type CVVersionRepository interface {
	ListByUserID(ctx context.Context, userID int64) (*domain.UserProfile, []domain.CVVersion, error)
	CountByUserID(ctx context.Context, userID int64) (int, error)
	GetOwnedByID(ctx context.Context, userID, versionID int64) (*domain.CVVersion, error)
	CreateFromMaster(ctx context.Context, userID int64, versionName, email, shareableLinkID, actor string, nowUnix int64) (*domain.CVVersion, error)
	CreateFromUpload(ctx context.Context, user *domain.User, versionName, fileURL, filePath, shareableLinkID, actor string, nowUnix int64, enforceSingleFreeUpload bool) (*domain.CVVersion, error)
	UpdateOwned(ctx context.Context, userID, versionID int64, patch domain.CVVersionPatch, actor string, nowUnix int64) (*domain.CVVersion, error)
	DeleteOwned(ctx context.Context, userID, versionID int64) error
}

type FileStorage interface {
	Download(ctx context.Context, objectPath string, maxBytes int64) ([]byte, error)
}

type CVAIProcessor interface {
	ParseCVText(ctx context.Context, userID int64, cvText string) (*domain.CVParsedResult, error)
	ParseCVFile(ctx context.Context, userID int64, fileBytes []byte, mimeType string) (*domain.CVParsedResult, error)
	RewriteCVSection(ctx context.Context, userID int64, fullCVContext, targetText string) (string, error)
}

type EntitlementChecker interface {
	Check(ctx context.Context, user *domain.User, featureKey string) error
}
