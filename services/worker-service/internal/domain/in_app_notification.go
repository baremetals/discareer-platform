package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"unicode/utf8"
)

const (
	DefaultNotificationsLimit = 50
	MaxNotificationsLimit     = 100
	MaxMarkReadBatchSize      = 100
	MaxNotificationIDRunes    = 128
)

var (
	ErrNotificationNotFound = errors.New("notification not found")
	ErrForbidden            = errors.New("not authorized to access this notification")
	ErrInvalidInput         = errors.New("invalid input")
	ErrStoreUnavailable     = errors.New("notification store unavailable")
	ErrStoreNotConfigured   = errors.New("notification store not configured")
	ErrAlreadyExists        = errors.New("notification already exists")
)

// ValidationError carries a client-safe validation detail while unwrapping to ErrInvalidInput.
type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string {
	if e == nil || e.Message == "" {
		return ErrInvalidInput.Error()
	}
	return e.Message
}

func (e *ValidationError) Unwrap() error {
	return ErrInvalidInput
}

// InAppNotification represents a user-facing Firestore notification record.
type InAppNotification struct {
	ID                  string
	Title               string
	UserID              string
	Type                *string
	Message             string
	Read                bool
	CreatedAt           *int64
	ItemID              any
	PrimaryButtonText   *string
	SecondaryButtonText *string
	LogoURL             *string
	Active              *bool
}

// CreateInAppInput holds fields for creating a new Firestore notification document.
type CreateInAppInput struct {
	UserID              string
	Type                string
	Title               string
	Message             string
	RelatedItemID       *string
	RelatedItemType     *string
	PrimaryButtonText   *string
	SecondaryButtonText *string
	LogoURL             *string
	Active              bool
	IdempotencyKey      string
}

// NotificationTemplate is the domain representation of a CMS notification template.
type NotificationTemplate struct {
	Key                 string
	Type                string
	Title               string
	MessageTemplate     string
	PrimaryButtonText   string
	SecondaryButtonText string
}

// ValidateNotificationID blocks empty IDs, whitespace padding, path traversal, and oversized IDs.
func ValidateNotificationID(id string) error {
	if id == "" || strings.TrimSpace(id) == "" {
		return &ValidationError{Message: "notification id is required"}
	}
	if strings.TrimSpace(id) != id {
		return &ValidationError{Message: "notification id must not contain leading or trailing whitespace"}
	}
	if utf8.RuneCountInString(id) > MaxNotificationIDRunes {
		return &ValidationError{Message: "notification id exceeds maximum length of 128 characters"}
	}
	if strings.Contains(id, "/") || strings.Contains(id, "\\") || strings.Contains(id, "..") || strings.ContainsRune(id, '\x00') {
		return &ValidationError{Message: "invalid notification id"}
	}
	if id == "." || (strings.HasPrefix(id, "__") && strings.HasSuffix(id, "__")) {
		return &ValidationError{Message: "invalid notification id"}
	}
	return nil
}

// SanitizeIdempotencyDocID derives a deterministic Firestore-safe document ID from an idempotency key.
// Returns "" when key is empty or whitespace.
func SanitizeIdempotencyDocID(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(key))
	for i := 0; i < len(key); i++ {
		c := key[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	sanitized := b.String()
	for strings.Contains(sanitized, "..") {
		sanitized = strings.ReplaceAll(sanitized, "..", "_")
	}
	if sanitized == "." || (strings.HasPrefix(sanitized, "__") && strings.HasSuffix(sanitized, "__")) {
		sanitized = "k_" + sanitized
	}
	if len(sanitized) <= MaxNotificationIDRunes && sanitized == key {
		return sanitized
	}
	// Append short deterministic SHA-256 suffix whenever truncation or character replacement occurred
	// so distinct raw keys never collide after sanitization.
	sum := sha256.Sum256([]byte(key))
	suffix := "_" + hex.EncodeToString(sum[:8])
	maxPrefix := MaxNotificationIDRunes - len(suffix)
	if len(sanitized) > maxPrefix {
		sanitized = sanitized[:maxPrefix]
	}
	return sanitized + suffix
}

// RenderTemplate performs a single-pass {key} placeholder interpolation without double-expansion.
// Missing keys are preserved verbatim (e.g., "{unknown}").
func RenderTemplate(tmpl string, vars map[string]string) string {
	if tmpl == "" || len(vars) == 0 {
		return tmpl
	}
	var b strings.Builder
	b.Grow(len(tmpl))
	for i := 0; i < len(tmpl); {
		if tmpl[i] == '{' {
			end := -1
			for j := i + 1; j < len(tmpl); j++ {
				if tmpl[j] == '{' {
					break
				}
				if tmpl[j] == '}' {
					end = j
					break
				}
			}
			if end > i+1 {
				key := tmpl[i+1 : end]
				if val, ok := vars[key]; ok {
					b.WriteString(val)
					i = end + 1
					continue
				}
			}
		}
		b.WriteByte(tmpl[i])
		i++
	}
	return b.String()
}
