// Package errfmt defines semantic exit codes and structured machine-readable errors
// shared across CLI, HTTP REST (RFC 9457), and MCP surfaces.
package errfmt

import (
	"errors"
	"fmt"
)

// ExitCode maps domain and operational failures to fixed semantic process exit codes.
type ExitCode int

const (
	ExitOK                 ExitCode = 0
	ExitGeneral            ExitCode = 1
	ExitUsage              ExitCode = 2
	ExitEmpty              ExitCode = 3
	ExitAuthRequired       ExitCode = 4
	ExitNotFound           ExitCode = 5
	ExitForbidden          ExitCode = 6
	ExitRateLimited        ExitCode = 7
	ExitRetryable          ExitCode = 8
	ExitInvariantViolation ExitCode = 9
	ExitConfig             ExitCode = 10
)

// ExitCodeInfo documents a single semantic exit code for `books exit-codes --json`.
type ExitCodeInfo struct {
	Code        ExitCode `json:"code"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
}

// AllExitCodes returns the canonical exit-code catalog in ascending order.
func AllExitCodes() []ExitCodeInfo {
	return []ExitCodeInfo{
		{Code: ExitOK, Name: "ok", Description: "Command succeeded"},
		{Code: ExitGeneral, Name: "error", Description: "General or unexpected runtime error"},
		{Code: ExitUsage, Name: "usage", Description: "Invalid CLI flags, arguments, or request syntax"},
		{Code: ExitEmpty, Name: "empty", Description: "Query succeeded with zero matching results"},
		{Code: ExitAuthRequired, Name: "auth_required", Description: "Missing, expired, or invalid credentials"},
		{Code: ExitNotFound, Name: "not_found", Description: "Requested entity, account, or resource not found"},
		{Code: ExitForbidden, Name: "forbidden", Description: "Authenticated actor lacks required role, pack, or approval authority"},
		{Code: ExitRateLimited, Name: "rate_limited", Description: "Upstream bank/provider or server rate limit reached"},
		{Code: ExitRetryable, Name: "retryable", Description: "Transient network, lock, or upstream error; safe to retry with same idempotency key"},
		{Code: ExitInvariantViolation, Name: "invariant_violation", Description: "Accounting invariant refused mutation (unbalanced entry, locked period, failed tie-out, CAS conflict)"},
		{Code: ExitConfig, Name: "config", Description: "Invalid or missing configuration, profile, or master key"},
	}
}

// CodedError carries a machine-readable error type, hint, and semantic exit code.
type CodedError struct {
	Exit   ExitCode `json:"exit_code"`
	Code   string   `json:"code"`
	Detail string   `json:"message"`
	Hint   string   `json:"hint,omitempty"`
	Cause  error    `json:"-"`
}

// Error implements the error interface.
func (e *CodedError) Error() string {
	if e.Hint != "" {
		return fmt.Sprintf("%s: %s (hint: %s)", e.Code, e.Detail, e.Hint)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Detail)
}

// Unwrap returns the underlying error for errors.Is / errors.As.
func (e *CodedError) Unwrap() error { return e.Cause }

// New constructs a CodedError with a fixed semantic exit code.
func New(exit ExitCode, code, detail, hint string, cause error) *CodedError {
	return &CodedError{
		Exit:   exit,
		Code:   code,
		Detail: detail,
		Hint:   hint,
		Cause:  cause,
	}
}

// CodeOf extracts the ExitCode from any error, defaulting to ExitGeneral.
func CodeOf(err error) ExitCode {
	if err == nil {
		return ExitOK
	}
	var ce *CodedError
	if errors.As(err, &ce) {
		return ce.Exit
	}
	return ExitGeneral
}

// HintOf extracts the user-facing hint from a CodedError, if present.
func HintOf(err error) string {
	var ce *CodedError
	if errors.As(err, &ce) {
		return ce.Hint
	}
	return ""
}
