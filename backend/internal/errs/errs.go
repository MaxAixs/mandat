// Package errs defines the application's sentinel errors.
// Callers classify failures with errors.Is against these values.
package errs

import (
	"errors"
	"fmt"
)

var (
	ErrNewsNotFound         = errors.New("news not found")
	ErrAdFormatNotFound     = errors.New("ad format not found")
	ErrContactNotFound      = errors.New("contact not found")
	ErrArchiveImageNotFound = errors.New("archive image not found")
	ErrObjectNotFound       = errors.New("storage object not found")
	ErrInvalidInput         = errors.New("invalid input")
	ErrConflict             = errors.New("resource conflict")
	ErrPayloadTooLarge      = errors.New("payload too large")
	ErrServiceUnavailable   = errors.New("service unavailable")
	ErrUnauthorized         = errors.New("unauthorized")
	ErrUnauthenticated      = errors.New("authentication required")
	ErrForbidden            = errors.New("forbidden")
	ErrUntrustedOrigin      = errors.New("untrusted request origin")
	ErrTooManyRequests      = errors.New("too many requests")

	ErrExchangeRatesNotFound = errors.New("exchange rates not found")
	ErrFuelRatesNotFound     = errors.New("fuel rates not found")
	ErrTelegramStatsNotFound = errors.New("telegram stats not found")

	// ErrTranslationRejected is a translation the provider refused for good (bad request,
	// auth, unusable output); retrying it unchanged cannot succeed.
	ErrTranslationRejected = errors.New("translation rejected")
)

// ValidationError describes a rejected input field.
// It unwraps to ErrInvalidInput, so errors.Is keeps working for callers
// that only need the error class.
type ValidationError struct {
	Field  string
	Reason string
}

// Error implements error.
func (e *ValidationError) Error() string {
	return fmt.Sprintf("invalid %s: %s", e.Field, e.Reason)
}

// Unwrap exposes the sentinel error used for classification.
func (e *ValidationError) Unwrap() error { return ErrInvalidInput }

// NewValidationError builds a field-scoped validation error.
func NewValidationError(field, reason string) *ValidationError {
	return &ValidationError{Field: field, Reason: reason}
}
