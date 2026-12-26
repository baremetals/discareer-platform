package domain

import "errors"

var (
	ErrPermanentFailure = errors.New("permanent message processing failure")
	ErrTransientFailure = errors.New("transient message processing failure")
)

type OTPEmail struct {
	ToEmail          string
	OTPCode          string
	ExpiresInMinutes int
}
