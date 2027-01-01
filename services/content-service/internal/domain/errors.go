package domain

import "errors"

var (
	ErrNotFound            = errors.New("resource not found")
	ErrAlreadyBookmarked   = errors.New("item already bookmarked")
	ErrInvalidInput        = errors.New("invalid input")
	ErrUnauthorized        = errors.New("unauthorized")
	ErrForbidden           = errors.New("forbidden")
	ErrUserNotFound        = errors.New("user not found")
	ErrUpstreamUnavailable = errors.New("upstream service unavailable")
)

// ValidationError carries a client-safe validation message while unwrapping to ErrInvalidInput.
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
