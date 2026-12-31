package domain

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	UserStatusActive  = "active"
	UserStatusBanned  = "banned"
	UserStatusDeleted = "deleted"

	ProviderEmail  = "system_email_firebase"
	ProviderGoogle = "google.com"
	ProviderApple  = "apple.com"

	OTPPrefixLogin        = "PendingLogin"
	OTPPrefixRegistration = "PendingRegistration"
	OTPPrefixRestore      = "PendingRestore"

	OTPResendAttemptLimit = 3
	OTPResendCooldown     = 60 * time.Second
	RestoreGraceWindow    = 90 * 24 * time.Hour

	MaxAuditActorRunes = 50

	CompletionFlagApplications    = "has_applications"
	CompletionFlagRecommendations = "has_recommendations"
	CompletionFlagConversations   = "has_conversations"
	CompletionFlagAssessment      = "has_assessment"
)

var (
	ErrUserNotFound          = errors.New("user not found")
	ErrUserAlreadyExists     = errors.New("an account with this email already exists")
	ErrUserBanned            = errors.New("this account has been suspended")
	ErrProviderMismatch      = errors.New("account registered with a different sign-in provider")
	ErrAccountNotDeleted     = errors.New("account is not deleted")
	ErrInvalidOTP            = errors.New("verification code expired or invalid")
	ErrResendLimitReached    = errors.New("too many resend attempts; please start again")
	ErrResendCooldown        = errors.New("please wait before requesting another code")
	ErrUnauthorized          = errors.New("unauthorized")
	ErrForbidden             = errors.New("forbidden")
	ErrInvalidInput          = errors.New("invalid input")
	ErrUpstreamIdentity      = errors.New("identity provider error")
	ErrUnknownCompletionFlag = errors.New("unknown completion flag")
)

type ProviderMismatchError struct {
	ExpectedDisplay string
}

func (e ProviderMismatchError) Error() string {
	return fmt.Sprintf("This account was registered with %s. Please use that method to sign in.", e.ExpectedDisplay)
}

func (e ProviderMismatchError) Unwrap() error { return ErrProviderMismatch }

type ResendCooldownError struct {
	RemainingSeconds int
}

func (e ResendCooldownError) Error() string {
	return fmt.Sprintf("Please wait %d seconds before requesting another code.", e.RemainingSeconds)
}

func (e ResendCooldownError) Unwrap() error { return ErrResendCooldown }

type User struct {
	ID                    int64
	FirebaseID            string
	Email                 string
	FirstName             string
	LastName              string
	UserAIName            *string
	Avatar                *string
	Bio                   *string
	Status                string
	Role                  string
	Provider              string
	ProviderID            string
	AcceptedTerms         bool
	HasTakenQuestionnaire bool
	HasUserOnboarded      bool
	SelectedCareerPaths   []string
	SelectedInterests     []string
	UserMetadata          map[string]any
	StripeCustomerID      string
	SubscriptionStatus    string
	CreatedAt             int64
	UpdatedAt             int64
	DeletedAt             *time.Time
	DeletedBy             string
	ProfileID             *int64
	Device                *UserDevice
}

func (u *User) FullName() string {
	if u == nil {
		return ""
	}
	return strings.TrimSpace(u.FirstName + " " + u.LastName)
}

type UserPatch struct {
	Email                 *string
	FirstName             *string
	LastName              *string
	Avatar                *string
	Bio                   *string
	HasTakenQuestionnaire *bool
	HasUserOnboarded      *bool
	SelectedInterests     *[]string
	SelectedCareerPaths   *[]string
}

func (p UserPatch) IsEmpty() bool {
	return p.Email == nil &&
		p.FirstName == nil &&
		p.LastName == nil &&
		p.Avatar == nil &&
		p.Bio == nil &&
		p.HasTakenQuestionnaire == nil &&
		p.HasUserOnboarded == nil &&
		p.SelectedInterests == nil &&
		p.SelectedCareerPaths == nil
}

type UserDevice struct {
	ID                      int64
	UserID                  int64
	DeviceID                string
	DeviceName              *string
	DeviceType              *string
	DeviceModel             *string
	DeviceOSVersion         *string
	AppVersion              *string
	FCMToken                *string
	IsActive                bool
	LastActiveAt            int64
	Settings                map[string]any
	NotificationPreferences map[string]any
}

type DeviceSettingsPatch struct {
	DeviceID                string
	DeviceName              *string
	DeviceType              *string
	DeviceModel             *string
	DeviceOSVersion         *string
	AppVersion              *string
	FCMToken                *string
	Settings                map[string]any
	NotificationPreferences map[string]any
}

type CompletionSummary struct {
	HasAvatar             bool
	HasTakenQuestionnaire bool
	HasProfileData        bool
	HasCVVersions         bool
	Flags                 map[string]bool
}

type CompletionTask struct {
	ID          string
	Label       string
	IsCompleted bool
	ActionURL   string
}

type CompletionStatus struct {
	Tasks    []CompletionTask
	Progress int
}

// IsValidCompletionFlag returns true iff flag is an allowed cross-service completion projection key.
func IsValidCompletionFlag(flag string) bool {
	switch flag {
	case CompletionFlagApplications,
		CompletionFlagRecommendations,
		CompletionFlagConversations,
		CompletionFlagAssessment:
		return true
	default:
		return false
	}
}

// BuildCompletionStatus computes the 7 canonical onboarding tasks and rounded progress percentage.
func BuildCompletionStatus(s CompletionSummary) CompletionStatus {
	flags := s.Flags
	if flags == nil {
		flags = map[string]bool{}
	}
	hasAssessment := s.HasTakenQuestionnaire || flags[CompletionFlagAssessment]

	tasks := []CompletionTask{
		{
			ID:          "upload_cv",
			Label:       "Complete profile builder by uploading your CV",
			IsCompleted: s.HasProfileData,
			ActionURL:   "/dashboard/profile",
		},
		{
			ID:          "create_cv_version",
			Label:       "Create a CV version from your profile",
			IsCompleted: s.HasCVVersions,
			ActionURL:   "/dashboard/cv-versions",
		},
		{
			ID:          "track_application",
			Label:       "Track one application",
			IsCompleted: flags[CompletionFlagApplications],
			ActionURL:   "/dashboard/tracker",
		},
		{
			ID:          "take_questionnaire",
			Label:       "Take questionnaire",
			IsCompleted: hasAssessment,
			ActionURL:   "/dashboard/career-assessment",
		},
		{
			ID:          "create_recommendation",
			Label:       "Create a recommendation",
			IsCompleted: flags[CompletionFlagRecommendations],
			ActionURL:   "/dashboard/recommendations",
		},
		{
			ID:          "ask_ai",
			Label:       "Ask the AI one question",
			IsCompleted: flags[CompletionFlagConversations],
			ActionURL:   "/dashboard/chat",
		},
		{
			ID:          "upload_pic",
			Label:       "Upload a profile pic",
			IsCompleted: s.HasAvatar,
			ActionURL:   "#",
		},
	}

	completed := 0
	for _, t := range tasks {
		if t.IsCompleted {
			completed++
		}
	}
	progress := int(math.Round((float64(completed) / float64(len(tasks))) * 100))
	return CompletionStatus{Tasks: tasks, Progress: progress}
}

// TruncateAuditActor trims and truncates an actor name to maxRunes (defaulting to "system")
// so VARCHAR(50) audit columns never trigger Postgres 22001 truncation errors.
func TruncateAuditActor(name string, maxRunes int) string {
	cleaned := strings.TrimSpace(name)
	if cleaned == "" {
		return "system"
	}
	if maxRunes <= 0 || utf8.RuneCountInString(cleaned) <= maxRunes {
		return cleaned
	}
	runes := []rune(cleaned)
	return strings.TrimSpace(string(runes[:maxRunes]))
}

const OnboardingTrialProductID = "ONBOARDING-PRO-TRIAL"

type OnboardingPolicy struct {
	Status    string
	TrialDays int
}

type PendingAuth struct {
	Email                     string    `json:"email"`
	FirstName                 string    `json:"firstName,omitempty"`
	LastName                  string    `json:"lastName,omitempty"`
	AcceptedTerms             bool      `json:"acceptedTerms,omitempty"`
	AppType                   string    `json:"appType,omitempty"`
	Channel                   string    `json:"channel,omitempty"`
	Intent                    string    `json:"intent,omitempty"`
	InitialSubscriptionStatus string    `json:"initialSubscriptionStatus,omitempty"`
	TrialDurationDays         int       `json:"trialDurationDays,omitempty"`
	ResendCount               int       `json:"resendCount"`
	LastResendAt              time.Time `json:"lastResendAt,omitempty"`
}

// CheckCanAuthenticate enforces AuthPolicy rules (banned check + single-provider enforcement).
func CheckCanAuthenticate(user *User, attemptedProvider string) error {
	if user == nil {
		return ErrUserNotFound
	}
	if strings.EqualFold(user.Status, UserStatusBanned) {
		return ErrUserBanned
	}
	expected := user.Provider
	if expected == "" {
		expected = ProviderEmail
	}
	if expected != attemptedProvider {
		display := expected
		switch expected {
		case ProviderEmail:
			display = "Email"
		case ProviderGoogle:
			display = "Google"
		case ProviderApple:
			display = "Apple"
		}
		return ProviderMismatchError{ExpectedDisplay: display}
	}
	return nil
}

// CheckResendEligibility enforces max resend attempts and cooldown window.
func CheckResendEligibility(pending *PendingAuth, now time.Time) error {
	if pending.ResendCount >= OTPResendAttemptLimit {
		return ErrResendLimitReached
	}
	if !pending.LastResendAt.IsZero() {
		elapsed := now.Sub(pending.LastResendAt)
		if elapsed < OTPResendCooldown {
			remaining := int((OTPResendCooldown - elapsed).Seconds())
			if remaining < 1 {
				remaining = 1
			}
			return ResendCooldownError{RemainingSeconds: remaining}
		}
	}
	return nil
}

// CamelToSnake converts camelCase / kebab-case / space-separated identifiers to snake_case
// (matching discareer-server camel_to_snake for onboarding channel resolution and metadata).
func CamelToSnake(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	runes := []rune(trimmed)
	var b strings.Builder
	b.Grow(len(runes) + 4)
	lastUnderscore := false
	for i, r := range runes {
		if r == '-' || r == ' ' || r == '_' {
			if b.Len() > 0 && !lastUnderscore {
				b.WriteRune('_')
				lastUnderscore = true
			}
			continue
		}
		if unicode.IsUpper(r) {
			if i > 0 && !lastUnderscore {
				prev := runes[i-1]
				nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
				if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower) {
					b.WriteRune('_')
				}
			}
			b.WriteRune(unicode.ToLower(r))
			lastUnderscore = false
			continue
		}
		b.WriteRune(unicode.ToLower(r))
		lastUnderscore = false
	}
	return strings.Trim(b.String(), "_")
}

// BuildOnboardingMetadata constructs normalized user_metadata for new signups.
func BuildOnboardingMetadata(channel, intent string) map[string]any {
	meta := map[string]any{}
	if normChannel := CamelToSnake(channel); normChannel != "" {
		meta["onboarding_channel"] = normChannel
	}
	if trimmedIntent := strings.TrimSpace(intent); trimmedIntent != "" {
		meta["onboarding_intent"] = trimmedIntent
	}
	return meta
}
