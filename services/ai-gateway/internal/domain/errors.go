package domain

import (
	"errors"
	"fmt"
)

var (
	ErrInvalidInput        = errors.New("invalid input")
	ErrSafetyBlocked       = errors.New("safety blocked")
	ErrRateLimited         = errors.New("rate limited")
	ErrCircuitOpen         = errors.New("circuit open")
	ErrProviderUnavailable = errors.New("provider unavailable")
	ErrModelNotFound       = errors.New("model not found")
	ErrTimeout             = errors.New("timeout")
	ErrSchemaViolation     = errors.New("schema violation")
)

// DomainError wraps a canonical sentinel error with a machine-readable reason and detail message.
type DomainError struct {
	Sentinel error
	Reason   string
	Detail   string
}

func (e *DomainError) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("%s: %s", e.Sentinel.Error(), e.Detail)
	}
	return e.Sentinel.Error()
}

func (e *DomainError) Unwrap() error {
	return e.Sentinel
}

func NewError(sentinel error, reason, detail string) error {
	return &DomainError{
		Sentinel: sentinel,
		Reason:   reason,
		Detail:   detail,
	}
}
