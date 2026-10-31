package crypto

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var (
	// ErrKeyProviderUnavailable marks a failure to reach the KeyProvider; callers map it to UNAVAILABLE.
	ErrKeyProviderUnavailable = errors.New("crypto: key provider unavailable")
	ErrKeysNotLoaded          = errors.New("crypto: keys not loaded")
	ErrMalformed              = errors.New("crypto: sealed value is malformed")
	ErrIntegrity              = errors.New("crypto: sealed value failed authentication (tampered, corrupted, or bound to another owner)")
	ErrNoAssociatedData       = errors.New("crypto: associated data must bind the sealed value to its owner")
)

// failure reasons, used as metric label values.
const (
	reasonMalformed           = "malformed"
	reasonIntegrity           = "integrity"
	reasonProviderUnavailable = "provider_unavailable"
	reasonProviderError       = "provider_error"
)

func failureReasons() []string {
	return []string{reasonMalformed, reasonIntegrity, reasonProviderUnavailable, reasonProviderError}
}

func failureReason(err error) string {
	switch {
	case errors.Is(err, ErrMalformed):
		return reasonMalformed
	case errors.Is(err, ErrIntegrity):
		return reasonIntegrity
	case errors.Is(err, ErrKeyProviderUnavailable):
		return reasonProviderUnavailable
	default:
		return reasonProviderError
	}
}

func isUnavailable(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	switch status.Code(err) {
	case codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted:
		return true
	default:
		return false
	}
}

func providerError(op string, err error) error {
	if isUnavailable(err) {
		return fmt.Errorf("%w: %s: %w", ErrKeyProviderUnavailable, op, err)
	}
	return fmt.Errorf("crypto: key provider %s: %w", op, err)
}
