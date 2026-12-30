package aiclient

import (
	"errors"
	"fmt"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const errorDomain = "discareer.ai.v1"

var (
	ErrInvalidInput        = errors.New("ai invalid input")
	ErrSafetyBlocked       = errors.New("ai safety blocked")
	ErrRateLimited         = errors.New("ai rate limited")
	ErrCircuitOpen         = errors.New("ai circuit open")
	ErrProviderUnavailable = errors.New("ai provider unavailable")
	ErrTimeout             = errors.New("ai timeout")
	ErrSchemaViolation     = errors.New("ai schema violation")
)

// decodeGRPCError maps structured errdetails.ErrorInfo (falling back to gRPC status code)
// into typed sentinel errors without fragile string matching.
func decodeGRPCError(err error) error {
	if err == nil {
		return nil
	}
	st, ok := status.FromError(err)
	if !ok {
		return err
	}

	for _, detail := range st.Details() {
		ei, ok := detail.(*errdetails.ErrorInfo)
		if !ok || ei.Domain != errorDomain {
			continue
		}
		switch ei.Reason {
		case "INVALID_INPUT":
			return fmt.Errorf("%w: %s", ErrInvalidInput, st.Message())
		case "SAFETY_BLOCKED":
			return fmt.Errorf("%w: %s", ErrSafetyBlocked, st.Message())
		case "RATE_LIMITED":
			return fmt.Errorf("%w: %s", ErrRateLimited, st.Message())
		case "CIRCUIT_OPEN":
			return fmt.Errorf("%w: %s", ErrCircuitOpen, st.Message())
		case "PROVIDER_UNAVAILABLE":
			return fmt.Errorf("%w: %s", ErrProviderUnavailable, st.Message())
		case "TIMEOUT":
			return fmt.Errorf("%w: %s", ErrTimeout, st.Message())
		case "SCHEMA_VIOLATION":
			return fmt.Errorf("%w: %s", ErrSchemaViolation, st.Message())
		}
	}

	switch st.Code() {
	case codes.InvalidArgument:
		return fmt.Errorf("%w: %s", ErrInvalidInput, st.Message())
	case codes.FailedPrecondition:
		return fmt.Errorf("%w: %s", ErrSafetyBlocked, st.Message())
	case codes.ResourceExhausted:
		return fmt.Errorf("%w: %s", ErrRateLimited, st.Message())
	case codes.DeadlineExceeded:
		return fmt.Errorf("%w: %s", ErrTimeout, st.Message())
	case codes.Unavailable:
		return fmt.Errorf("%w: %s", ErrProviderUnavailable, st.Message())
	default:
		return err
	}
}
