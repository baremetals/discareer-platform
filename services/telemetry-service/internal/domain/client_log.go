package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	MaxContextKeys    = 20
	MaxContextBytes   = 2048
	MaxShortRunes     = 32
	MaxOSVersionRunes = 64
	MaxMediumRunes    = 120
	MaxMessageRunes   = 1000
	MaxStackRunes     = 4000
	MaxScrubDepth     = 8

	LevelError   = "error"
	LevelWarning = "warning"
	LevelFatal   = "fatal"

	PlatformIOS     = "ios"
	PlatformAndroid = "android"
	PlatformWeb     = "web"
	PlatformUnknown = "unknown"

	DefaultErrorType = "ClientError"
)

var ErrValidation = errors.New("validation failed")

type ValidationError struct {
	Detail string
}

func (e *ValidationError) Error() string { return e.Detail }
func (e *ValidationError) Unwrap() error { return ErrValidation }

type ClientLogInput struct {
	Level        string
	Platform     string
	Environment  string
	AppVersion   string
	BuildNumber  string
	OSVersion    string
	ErrorType    string
	Message      string
	Stack        string
	Endpoint     string
	Screen       string
	StatusCode   *int
	UserID       string
	HasUserID    bool
	UserIDInt    *int64
	Context      map[string]any
	ClientSource string
}

type ScrubbedLog struct {
	Level        string
	Platform     string
	Environment  string
	AppVersion   string
	BuildNumber  string
	OSVersion    string
	ErrorType    string
	Message      string
	Stack        string
	Endpoint     string
	Screen       string
	StatusCode   *int
	UserID       any
	Context      map[string]any
	ClientSource string
	LogLine      string
}

var (
	sensitiveHeaderNames = map[string]struct{}{
		"authorization":       {},
		"proxy-authorization": {},
		"x-api-key":           {},
		"api-key":             {},
		"cookie":              {},
		"set-cookie":          {},
		"x-csrf-token":        {},
		"x-auth-token":        {},
		"x-device-id":         {},
	}

	sensitivePIIKeys = map[string]struct{}{
		"email":                {},
		"user_email":           {},
		"firstname":            {},
		"lastname":             {},
		"first_name":           {},
		"last_name":            {},
		"full_name":            {},
		"fullname":             {},
		"phone":                {},
		"phone_number":         {},
		"address":              {},
		"postcode":             {},
		"verification_code":    {},
		"otp":                  {},
		"device_id":            {},
		"fcm_token":            {},
		"work_experiences":     {},
		"education_history":    {},
		"cv_text":              {},
		"raw_text":             {},
		"professional_summary": {},
		"bio":                  {},
		"ip_address":           {},
		"username":             {},
	}

	reBearerToken = regexp.MustCompile(`(?i)(Bearer\s+)[A-Za-z0-9\-._~+/]+=*`)
	reSecretKV    = regexp.MustCompile(`(?i)(['"]?(?:authorization|x-api-key|api[_-]?key|cookie|set-cookie|password|client_secret|webhook_secret)['"]?\s*[:=]\s*['"]?)([^'",\s\}\]]+)`)
	reEmail       = regexp.MustCompile(`\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b`)
	rePIIKV       = regexp.MustCompile(`(?i)(['"]?(?:verification_code|otp|phone|phone_number|firstname|lastname|first_name|last_name|full_name|device_id|fcm_token)['"]?\s*[:=]\s*['"]?)([^'",\s\}\]]+)`)
)

func IsProductionEnv(env string) bool {
	switch strings.ToLower(strings.TrimSpace(env)) {
	case "production", "prod":
		return true
	default:
		return false
	}
}

func (in *ClientLogInput) NormalizeAndValidate() error {
	if in.Level == "" {
		in.Level = LevelError
	}
	switch in.Level {
	case LevelError, LevelWarning, LevelFatal:
	default:
		return &ValidationError{Detail: "level must be one of: error, warning, fatal"}
	}

	if in.Platform == "" {
		in.Platform = PlatformUnknown
	}
	switch in.Platform {
	case PlatformIOS, PlatformAndroid, PlatformWeb, PlatformUnknown:
	default:
		return &ValidationError{Detail: "platform must be one of: ios, android, web, unknown"}
	}

	if in.ErrorType == "" {
		in.ErrorType = DefaultErrorType
	}

	if utf8.RuneCountInString(in.Message) < 1 || utf8.RuneCountInString(in.Message) > MaxMessageRunes {
		return &ValidationError{Detail: fmt.Sprintf("message must be between 1 and %d characters", MaxMessageRunes)}
	}
	if utf8.RuneCountInString(in.Environment) > MaxShortRunes {
		return &ValidationError{Detail: fmt.Sprintf("environment must be at most %d characters", MaxShortRunes)}
	}
	if utf8.RuneCountInString(in.AppVersion) > MaxShortRunes {
		return &ValidationError{Detail: fmt.Sprintf("appVersion must be at most %d characters", MaxShortRunes)}
	}
	if utf8.RuneCountInString(in.BuildNumber) > MaxShortRunes {
		return &ValidationError{Detail: fmt.Sprintf("buildNumber must be at most %d characters", MaxShortRunes)}
	}
	if utf8.RuneCountInString(in.OSVersion) > MaxOSVersionRunes {
		return &ValidationError{Detail: fmt.Sprintf("osVersion must be at most %d characters", MaxOSVersionRunes)}
	}
	if utf8.RuneCountInString(in.ErrorType) > MaxMediumRunes {
		return &ValidationError{Detail: fmt.Sprintf("errorType must be at most %d characters", MaxMediumRunes)}
	}
	if utf8.RuneCountInString(in.Endpoint) > MaxMediumRunes {
		return &ValidationError{Detail: fmt.Sprintf("endpoint must be at most %d characters", MaxMediumRunes)}
	}
	if utf8.RuneCountInString(in.Screen) > MaxMediumRunes {
		return &ValidationError{Detail: fmt.Sprintf("screen must be at most %d characters", MaxMediumRunes)}
	}
	if utf8.RuneCountInString(in.Stack) > MaxStackRunes {
		return &ValidationError{Detail: fmt.Sprintf("stack must be at most %d characters", MaxStackRunes)}
	}

	if in.Context != nil {
		if len(in.Context) > MaxContextKeys {
			return &ValidationError{Detail: fmt.Sprintf("context must contain at most %d keys", MaxContextKeys)}
		}
		raw, err := json.Marshal(in.Context)
		if err != nil {
			return &ValidationError{Detail: "context must be valid JSON"}
		}
		if len(raw) > MaxContextBytes {
			return &ValidationError{Detail: fmt.Sprintf("context payload exceeds maximum size of %d bytes", MaxContextBytes)}
		}
	}
	return nil
}

// StripURLQuery removes query string and fragment so tokens/emails/codes in URLs cannot leak.
func StripURLQuery(raw string) string {
	if raw == "" {
		return ""
	}
	if u, err := url.Parse(raw); err == nil {
		u.RawQuery = ""
		u.ForceQuery = false
		u.Fragment = ""
		u.RawFragment = ""
		return u.String()
	}
	s := raw
	if idx := strings.IndexByte(s, '?'); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.IndexByte(s, '#'); idx >= 0 {
		s = s[:idx]
	}
	return s
}

func ScrubLogText(text string) string {
	if text == "" {
		return ""
	}
	out := reBearerToken.ReplaceAllString(text, "${1}[REDACTED]")
	out = reSecretKV.ReplaceAllString(out, "${1}[REDACTED]")
	return out
}

func ScrubPIIText(text string) string {
	out := ScrubLogText(text)
	if out == "" {
		return ""
	}
	out = reEmail.ReplaceAllString(out, "[REDACTED_EMAIL]")
	out = rePIIKV.ReplaceAllString(out, "${1}[REDACTED]")
	return out
}

func scrubString(s string, includePII bool) string {
	if includePII {
		return ScrubPIIText(s)
	}
	return ScrubLogText(s)
}

func isSensitiveKey(key string, includePII bool) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	if _, ok := sensitiveHeaderNames[lower]; ok {
		return true
	}
	if strings.Contains(lower, "token") || strings.Contains(lower, "secret") || strings.Contains(lower, "password") {
		return true
	}
	if includePII {
		if _, ok := sensitivePIIKeys[lower]; ok {
			return true
		}
	}
	return false
}

// ScrubValue recursively redacts sensitive keys and text values.
// Per Appraisal HIGH #4: depth > MaxScrubDepth is unconditionally replaced with "[REDACTED]".
func ScrubValue(v any, includePII bool, depth int) any {
	if depth > MaxScrubDepth {
		return "[REDACTED]"
	}
	switch val := v.(type) {
	case string:
		return scrubString(val, includePII)
	case map[string]any:
		cleaned := make(map[string]any, len(val))
		for k, item := range val {
			if isSensitiveKey(k, includePII) {
				cleaned[k] = "[REDACTED]"
			} else {
				cleaned[k] = ScrubValue(item, includePII, depth+1)
			}
		}
		return cleaned
	case []any:
		cleaned := make([]any, len(val))
		for i, item := range val {
			cleaned[i] = ScrubValue(item, includePII, depth+1)
		}
		return cleaned
	default:
		return v
	}
}

// Scrub produces a fully redacted ScrubbedLog across every string field and nested context map.
func (in ClientLogInput) Scrub(serviceEnv string) ScrubbedLog {
	includePII := IsProductionEnv(serviceEnv)

	clientEnv := in.Environment
	if clientEnv == "" {
		clientEnv = serviceEnv
	}

	safeMessage := scrubString(in.Message, includePII)
	safeStack := scrubString(in.Stack, includePII)
	safeErrorType := scrubString(in.ErrorType, includePII)
	safeEndpoint := scrubString(StripURLQuery(in.Endpoint), includePII)
	safeScreen := scrubString(in.Screen, includePII)
	safeEnv := scrubString(clientEnv, includePII)
	safeAppVer := scrubString(in.AppVersion, includePII)
	safeBuild := scrubString(in.BuildNumber, includePII)
	safeOS := scrubString(in.OSVersion, includePII)
	safeSource := scrubString(in.ClientSource, includePII)

	var safeUserID any
	if in.UserIDInt != nil {
		safeUserID = *in.UserIDInt
	} else if in.HasUserID {
		safeUserID = scrubString(in.UserID, includePII)
	}

	var safeCtx map[string]any
	if in.Context != nil {
		if m, ok := ScrubValue(in.Context, includePII, 0).(map[string]any); ok {
			safeCtx = m
		}
	}

	endpointPart := ""
	if safeEndpoint != "" {
		endpointPart = fmt.Sprintf(" (%s)", safeEndpoint)
	}
	logLine := fmt.Sprintf("[%s] %s%s: %s", in.Platform, safeErrorType, endpointPart, safeMessage)

	return ScrubbedLog{
		Level:        in.Level,
		Platform:     in.Platform,
		Environment:  safeEnv,
		AppVersion:   safeAppVer,
		BuildNumber:  safeBuild,
		OSVersion:    safeOS,
		ErrorType:    safeErrorType,
		Message:      safeMessage,
		Stack:        safeStack,
		Endpoint:     safeEndpoint,
		Screen:       safeScreen,
		StatusCode:   in.StatusCode,
		UserID:       safeUserID,
		Context:      safeCtx,
		ClientSource: safeSource,
		LogLine:      logLine,
	}
}
