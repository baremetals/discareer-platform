package domain

import "errors"

var (
	ErrPermanentFailure = errors.New("permanent message processing failure")
	ErrTransientFailure = errors.New("transient message processing failure")
)

type OTPEmail struct {
	ToEmail          string
	FirstName        string
	OTPCode          string
	MagicLinkURL     string
	Subject          string
	ExpiresInMinutes int
}

type WelcomeEmail struct {
	ToEmail   string
	FirstName string
}

type LifecycleEmail struct {
	ToEmail    string
	Name       string
	Subject    string
	Title      string
	Preheader  string
	BodyText   string
	ButtonURL  string
	ButtonText string
}
