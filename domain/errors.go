// Package domain defines the core business entities, fixed-point decimal math,
// state transitions, and validation invariants for okuri with zero external dependencies.
package domain

import (
	"errors"
	"fmt"
)

// Error is a constant sentinel error type compatible with gochecknoglobals.
type Error string

// Error implements the error interface.
func (e Error) Error() string {
	return string(e)
}

const (
	// ErrNotFound indicates the requested entity does not exist.
	ErrNotFound Error = "entity not found"
	// ErrConflict indicates an optimistic-concurrency mismatch (stale xRowVersion) or duplicate key.
	ErrConflict Error = "concurrency or uniqueness conflict"
	// ErrValidation indicates one or more entity fields violated domain constraints.
	ErrValidation Error = "validation failed"
	// ErrUnauthorized indicates the caller is not authenticated.
	ErrUnauthorized Error = "authentication required"
	// ErrForbidden indicates the caller lacks the required role for the operation.
	ErrForbidden Error = "insufficient permissions"
	// ErrOverflow indicates an arithmetic operation exceeded the representable fixed-point range.
	ErrOverflow Error = "numeric overflow"
	// ErrDivisionByZero indicates a fixed-point division attempted to divide by zero.
	ErrDivisionByZero Error = "division by zero"
	// ErrInvalidDecimal indicates a string or SQL value could not be parsed as a Decimal.
	ErrInvalidDecimal Error = "invalid decimal value"
	// ErrInvalidStateTransition indicates a consignment cannot move between the requested states.
	ErrInvalidStateTransition Error = "invalid consignment state transition"
	// ErrReadOnlyMode indicates mutations are temporarily rejected while a storage cutover is draining.
	ErrReadOnlyMode Error = "service is temporarily in read-only drain mode"
)

// ValidationError pairs ErrValidation with a specific field name and human-readable reason.
type ValidationError struct {
	Field  string
	Reason string
}

// Error implements the error interface.
func (e ValidationError) Error() string {
	return fmt.Sprintf("%s: %s: %s", ErrValidation, e.Field, e.Reason)
}

// Unwrap allows [errors.Is] to match ValidationError values against ErrValidation.
func (e ValidationError) Unwrap() error {
	return ErrValidation
}

// IsNotFound reports whether err wraps ErrNotFound.
func IsNotFound(err error) bool {
	return errors.Is(err, ErrNotFound)
}

// IsConflict reports whether err wraps ErrConflict.
func IsConflict(err error) bool {
	return errors.Is(err, ErrConflict)
}
