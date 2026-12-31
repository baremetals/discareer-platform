package cms

import "errors"

var (
	ErrNotConfigured    = errors.New("cms: sanity project id is not configured")
	ErrResponseTooLarge = errors.New("cms: sanity response exceeds 5 MiB limit")
)

type AppConfigVariable struct {
	Key          string  `json:"key"`
	ValueType    string  `json:"valueType"`
	StringValue  string  `json:"stringValue"`
	NumberValue  float64 `json:"numberValue"`
	BooleanValue bool    `json:"booleanValue"`
}

type OnboardingPolicy struct {
	Key       string `json:"key"`
	Status    string `json:"status"`
	TrialDays int    `json:"trialDays"`
}

type AppConfig struct {
	ID                 string              `json:"_id"`
	ConfigGroup        string              `json:"configGroup"`
	Variables          []AppConfigVariable `json:"variables"`
	OnboardingPolicies []OnboardingPolicy  `json:"onboardingPolicies"`
}

type TierFeature struct {
	Key          string  `json:"key"`
	ValueType    string  `json:"valueType"`
	BooleanValue bool    `json:"booleanValue"`
	NumberValue  float64 `json:"numberValue"`
}

type TierConfig struct {
	ID       string        `json:"_id"`
	Tier     string        `json:"tier"`
	Features []TierFeature `json:"features"`
}

type NotificationTemplate struct {
	Key                 string         `json:"key"`
	Type                string         `json:"type"`
	Title               string         `json:"title"`
	Body                string         `json:"body"`
	MessageTemplate     string         `json:"messageTemplate"`
	PrimaryButtonText   string         `json:"primaryButtonText"`
	SecondaryButtonText string         `json:"secondaryButtonText"`
	Raw                 map[string]any `json:"-"`
}

type AssessmentOption struct {
	Key                 string  `json:"_key"`
	Text                string  `json:"text"`
	DeepFocus           float64 `json:"deepFocus"`
	SocialContact       float64 `json:"socialContact"`
	StructurePreference float64 `json:"structurePreference"`
	AmbiguityTolerance  float64 `json:"ambiguityTolerance"`
	AbstractSystems     float64 `json:"abstractSystems"`
	PeopleEmpathy       float64 `json:"peopleEmpathy"`
}

type AssessmentQuestion struct {
	ID       string             `json:"_id"`
	Prompt   string             `json:"prompt"`
	Category string             `json:"category"`
	UIOrder  int                `json:"uiOrder"`
	Options  []AssessmentOption `json:"options"`
}

type TraitProfile struct {
	DeepFocus           float64 `json:"deepFocus"`
	SocialContact       float64 `json:"socialContact"`
	StructurePreference float64 `json:"structurePreference"`
	AmbiguityTolerance  float64 `json:"ambiguityTolerance"`
	AbstractSystems     float64 `json:"abstractSystems"`
	PeopleEmpathy       float64 `json:"peopleEmpathy"`
}

type CareerPath struct {
	ID                string           `json:"_id"`
	PostgresID        int64            `json:"postgresId"`
	Title             string           `json:"title"`
	Slug              map[string]any   `json:"slug"`
	Category          map[string]any   `json:"category"`
	Tags              []map[string]any `json:"tags"`
	Description       string           `json:"description"`
	DayToDayReality   string           `json:"dayToDayReality"`
	CoreCompetencies  []string         `json:"coreCompetencies"`
	IdealTraitProfile *TraitProfile    `json:"idealTraitProfile"`
}

type Article struct {
	ID         string         `json:"id"`
	Attributes map[string]any `json:"attributes"`
}

type ArticlePage struct {
	Data  []Article `json:"data"`
	Total int       `json:"total"`
}

type Tag struct {
	ID          int     `json:"id"`
	DocumentID  string  `json:"documentId"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	CreatedAt   string  `json:"createdAt"`
	UpdatedAt   string  `json:"updatedAt"`
	PublishedAt string  `json:"publishedAt"`
}

type TagPage struct {
	Data  []Tag `json:"data"`
	Total int   `json:"total"`
}

type LegalPage struct {
	ID         string         `json:"id"`
	Attributes map[string]any `json:"attributes"`
}
