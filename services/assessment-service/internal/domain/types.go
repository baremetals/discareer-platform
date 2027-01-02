package domain

import (
	"errors"
	"time"
)

const (
	StatusEvaluating = "evaluating"
	StatusCompleted  = "completed"
	StatusFailed     = "failed"

	ActionTypeSkillUpskill         = "skill_upskill"
	ActionTypePortfolioEvidence    = "portfolio_evidence"
	ActionTypeNetworkingCredential = "networking_credential"

	CompletionFlagAssessment    = "has_assessment"
	TemplateAssessmentCompleted = "assessment_completed"

	DefaultTopN           = 5
	MaxResponses          = 50
	MaxAnswerTextRunes    = 500
	MaxSelectionItems     = 50
	MaxSelectionItemRunes = 128

	CallerServiceName      = "assessment-service"
	TaskScore2Enrichment   = "score2_enrichment"
	StaleEvaluatingTimeout = 90 * time.Second
	MaxAIOutputBytes       = 64 * 1024
	MaxAIItemRunes         = 500
	MaxAIRationaleRunes    = 1000
	MaxPromptFieldRunes    = 500
	MaxAIRoles             = 5
)

var (
	ErrInvalidInput        = errors.New("invalid assessment input")
	ErrUserNotFound        = errors.New("user not found")
	ErrUpstreamUnavailable = errors.New("upstream service unavailable")
	ErrDBFailure           = errors.New("database failure")
	ErrInvalidAIOutput     = errors.New("invalid ai output")
	ErrPermanentFailure    = errors.New("permanent failure")
)

// TraitAxes lists the 6 polarizing psychometric axes used for Work-Style Fit scoring.
var TraitAxes = [6]string{
	"deepFocus",
	"socialContact",
	"structurePreference",
	"ambiguityTolerance",
	"abstractSystems",
	"peopleEmpathy",
}

// TraitVector holds scores across the 6 polarizing behavioral axes.
type TraitVector struct {
	DeepFocus           float64
	SocialContact       float64
	StructurePreference float64
	AmbiguityTolerance  float64
	AbstractSystems     float64
	PeopleEmpathy       float64
}

// AssessmentOption is one polarizing choice under an assessment question.
type AssessmentOption struct {
	Key                 string
	Text                string
	DeepFocus           float64
	SocialContact       float64
	StructurePreference float64
	AmbiguityTolerance  float64
	AbstractSystems     float64
	PeopleEmpathy       float64
}

// AssessmentQuestion represents a single situational assessment question from CMS or fallback.
type AssessmentQuestion struct {
	ID       string
	Prompt   string
	Category string
	UIOrder  int
	Options  []AssessmentOption
}

// CareerPathProfile represents a career path ideal psychometric profile from CMS or fallback.
type CareerPathProfile struct {
	ID                string
	PostgresID        int64
	Title             string
	Slug              string
	Description       string
	DayToDayReality   string
	CoreCompetencies  []string
	IdealTraitProfile TraitVector
}

// EffectiveID returns the positive Postgres integer ID when available,
// otherwise falling back to the Sanity document ID or slug.
func (c CareerPathProfile) EffectiveID() any {
	if c.PostgresID > 0 {
		return c.PostgresID
	}
	if c.ID != "" {
		return c.ID
	}
	return c.Slug
}

// UserAnswerInput represents a single submitted answer from the client.
type UserAnswerInput struct {
	QuestionID           string
	SelectedResponseText string
	SelectedOptionKey    string
}

// UserAnswerRecord is the normalized persisted representation of an answer.
type UserAnswerRecord struct {
	QuestionID           string
	SelectedResponseText string
	SelectedOptionKey    string
}

// SubmitAssessmentInput holds the validated client request to submit an assessment.
type SubmitAssessmentInput struct {
	SelectedCareerPaths []string
	SelectedInterests   []string
	Responses           []UserAnswerInput
}

// BridgeRoadmapAction represents one phase of the 3-phase transition bridge roadmap.
type BridgeRoadmapAction struct {
	ActionType         string
	Title              string
	Description        string
	EstimatedTimeframe string
}

// CareerMatchDualScore holds both Score 1 (Work-Style Fit) and Score 2 (Transition Readiness).
type CareerMatchDualScore struct {
	CareerPathID             any
	CareerPathTitle          string
	CareerPathSlug           string
	Description              string
	DayToDayReality          string
	CoreCompetencies         []string
	WorkStyleFitScore        float64
	TransitionReadinessScore float64
	WorkStyleAlignmentTag    string
	InherentStrengths        []string
	WorkStyleGaps            []string
	BridgeRoadmap            []BridgeRoadmapAction
	AdvisorRationale         string
	IsUserSelected           bool
}

// AssessmentSession is the persisted dual-score assessment session.
type AssessmentSession struct {
	SessionID           string
	UserID              int64
	FirebaseID          string
	Status              string
	IsAIEnriched        bool
	AIJobID             string
	SelectedInterests   []string
	SelectedCareerPaths []string
	UserAnswers         []UserAnswerRecord
	Results             []CareerMatchDualScore
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

// RecommendedPathAlias provides legacy camelCase summary fields alongside Dual-Score results.
type RecommendedPathAlias struct {
	CareerPathID          any
	CareerPathName        string
	CareerPathDescription string
	DynamicScore          float64
	FinalScore            float64
	PercentageScore       float64
}

// MatchDetailFactor represents a legacy attribute contribution factor.
type MatchDetailFactor struct {
	AttributeName       string
	Status              string
	UserScore           int
	RequiredThreshold   *int
	ContributionToScore *float64
}

// CareerPathMatchOutput represents one career path match from legacy user_career_path_scores.
type CareerPathMatchOutput struct {
	CareerPathID          int64
	CareerPathName        string
	CareerPathDescription string
	FinalScore            float64
	DynamicScore          float64
	PercentageScore       float64
	CriticalThresholdsMet bool
	MatchDetails          []MatchDetailFactor
}

// LegacyUserResponse represents a historical row in legacy user_responses.
type LegacyUserResponse struct {
	ID                    int64
	QuestionID            int64
	AssessmentSessionID   string
	SelectedResponseText  string
	SelectedResponseScore float64
	CreatedAt             int64
}

// LegacyCareerPathScore represents a historical row in legacy user_career_path_scores.
type LegacyCareerPathScore struct {
	ID                    int64
	UserID                int64
	AssessmentSessionID   string
	CareerPathID          int64
	CalculatedScore       float64
	IsRecommended         bool
	MatchDetails          []MatchDetailFactor
	CriticalThresholdsMet bool
	CreatedAt             int64
}

// LegacyMatchingResult represents the legacy MatchingResultOutput payload.
type LegacyMatchingResult struct {
	AssessmentSessionID string
	RecommendedPaths    []CareerPathMatchOutput
	UserSelectedPaths   []CareerPathMatchOutput
	CreatedAt           int64
}

// LatestAssessmentView represents the union result of GET /api/assessment/latest-assessment.
type LatestAssessmentView struct {
	Session         *AssessmentSession
	LegacyUserID    int64
	LegacyResponses []LegacyUserResponse
}

// UserCareerPathsView represents the union result of GET /api/users/me/(all-)career-paths.
type UserCareerPathsView struct {
	Session          *AssessmentSession
	RecommendedPaths []RecommendedPathAlias
	LegacyResult     *LegacyMatchingResult
}

// UserRef identifies a caller resolved via core-api gRPC.
type UserRef struct {
	ID         int64
	FirebaseID string
	Email      string
	FirstName  string
	LastName   string
}

// Score 2 AI enrichment domain types.
type (
	AIEnrichmentEvaluation struct {
		CareerPathSlug, AdvisorRationale string
		TransitionReadinessScore         float64
		InherentStrengths, WorkStyleGaps []string
		BridgeRoadmap                    []BridgeRoadmapAction
	}
	Score2JobInput struct {
		JobID, CorrelationID, UserID, SystemInstruction, UserPrompt, JSONSchema string
	}
	AIJobResult struct {
		JobID, CallerService, TaskName, CorrelationID, Output string
	}
	AIJobFailure struct {
		JobID, CallerService, TaskName, CorrelationID, ErrorCode, ErrorMessage string
		Retryable                                                              bool
	}
)
