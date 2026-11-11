// Package fault defines public, redacted errors shared by the local protocol.
package fault

import (
	"context"
	"errors"
)

type Error struct {
	Code        string `json:"code"`
	Message     string `json:"message"`
	Reason      string `json:"reason,omitempty"`
	Retry       string `json:"retry"`
	RequestID   string `json:"request_id"`
	OperationID string `json:"operation_id,omitempty"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// New accepts a machine-readable reason. Messages deliberately contain no
// database errors, paths, raw requests, or credentials.
func New(code, reason string) *Error {
	messages := map[string]string{
		"INVALID_ARGUMENT": "Invalid request", "UNAUTHENTICATED": "Identity required",
		"FORBIDDEN": "Access denied", "NOT_FOUND": "Object not found",
		"CONFLICT": "Request conflicts with current state", "STALE_PLAN": "Plan is no longer current",
		"NOT_READY": "Capability is not ready", "OWNERSHIP_LOST": "Ownership cannot be confirmed",
		"DEPENDENCY_BLOCKED": "Required dependency is unavailable", "RESOURCE_EXHAUSTED": "Resource limit exceeded",
		"DEADLINE_EXCEEDED": "Deadline exceeded", "COMMIT_UNKNOWN": "Commit requires reconciliation",
		"UNSUPPORTED_VERSION": "Unsupported contract version", "INTERNAL": "Internal operation failed",
	}
	message, ok := messages[code]
	if !ok {
		code, message = "INTERNAL", messages["INTERNAL"]
	}
	retry := "never"
	switch code {
	case "CONFLICT", "STALE_PLAN", "DEPENDENCY_BLOCKED", "UNSUPPORTED_VERSION":
		retry = "after-change"
	case "NOT_READY", "RESOURCE_EXHAUSTED":
		retry = "same-operation"
	case "COMMIT_UNKNOWN", "OWNERSHIP_LOST":
		retry = "reconcile"
	}
	return &Error{Code: code, Message: message, Reason: reason, Retry: retry}
}

func Public(err error) *Error {
	var public *Error
	if errors.As(err, &public) {
		c := *public
		return &c
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return New("DEADLINE_EXCEEDED", "request.deadline")
	}
	if errors.Is(err, context.Canceled) {
		return New("INVALID_ARGUMENT", "request.canceled")
	}
	return New("INTERNAL", "request.internal")
}
