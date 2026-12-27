// Package fons defines the preview contracts for trusted in-process modules.
// It has no Host, storage driver or background activity.
package fons

import (
	"context"
	"encoding/json"
	"time"
)

// SDK is the assembly protocol accepted by this preview.
const SDK = "go/preview.2"

// Module owns its migrations, data, services and runtime resources. The Host
// registers all modules before starting any. All dependencies are required.
type Module struct {
	ID, Version string
	Requires    []Dependency
	// Migrations are append-only SQLite scripts, numbered from one by position.
	Migrations []string
	Commands   []Command
	Start      func(context.Context, Scope) error
	Stop       func(context.Context) error
}

type Dependency struct{ ID, Version string }

// Scope belongs to one generation. Stop and cleanup must tolerate partial startup.
// Each module can register 32 concurrent workers and 128 cleanup callbacks.
// Names must contain 1–127 UTF-8 bytes without NUL. Check registration errors:
// an unregistered resource remains the caller's responsibility. A worker
// failure other than shutdown cancellation stops new admission on its Host.
type Scope interface {
	Go(string, func(context.Context) error) error
	OnClose(string, func(context.Context) error) error
}

// Principal is derived by the trusted adapter for each call. Role is a local
// policy input. Neither operation IDs nor targets grant access.
type Principal struct{ Name, Role string }

// Action.Kind is command, query or result. Result also protects replay.
type Action struct {
	Command, Kind string
	Target        json.RawMessage
}

// Command pairs one command with its public target projection. Access must
// explicitly be "deployment". Validate returns default-normalized input and its
// authorization scope. Plan can read its own projection outside the write.
// The Host revalidates those reads and permissions during commit.
type Command struct {
	ID, QueryID, Version, Access string
	RetryWindow                  time.Duration
	Validate                     func(json.RawMessage) (Input, error)
	ValidateTarget               func(json.RawMessage) (json.RawMessage, error)
	Plan                         func(context.Context, Input, Lookup) (any, error)
	Repository                   Repository
}

type Input struct{ Normalized, Target json.RawMessage }

type Lookup func(context.Context, json.RawMessage) (json.RawMessage, error)

// Repository is trusted owner code, distinct from request or plugin code.
// Project must include absence and version evidence. Apply must constrain
// writes to the validated target and check all owner preconditions. No
// external effects, escaped capabilities or transaction control are allowed.
type Repository struct {
	Project func(context.Context, Reader, json.RawMessage) (json.RawMessage, error)
	Apply   func(context.Context, Writer, Change) (json.RawMessage, error)
}

type Change struct {
	OperationID string
	Target      json.RawMessage
	Plan        any
}

// Reader scans the first row of a single SELECT within the owner callback.
// An absent row returns database/sql.ErrNoRows. Use placeholders for all data.
type Reader interface {
	Scan(query string, args []any, dest ...any) error
}

// Writer is borrowed only during Apply. Exec returns the affected row count.
type Writer interface {
	Reader
	Exec(statement string, args ...any) (int64, error)
}

type Result struct {
	OperationID    string          `json:"operation_id"`
	Outcome        string          `json:"outcome"`
	ResultContract string          `json:"result_contract"`
	Value          json.RawMessage `json:"value"`
}

// Error carries only redacted public information. Repository callbacks may
// return an Error with Code INVALID_ARGUMENT, CONFLICT or STALE_PLAN. The Host
// generates all other fields. Private errors never cross the SDK boundary.
type Error struct {
	Code        string `json:"code"`
	Message     string `json:"message"`
	Reason      string `json:"reason,omitempty"`
	Retry       string `json:"retry"`
	RequestID   string `json:"request_id"`
	OperationID string `json:"operation_id,omitempty"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }
