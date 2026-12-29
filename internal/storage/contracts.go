// Package storage defines the internal persistence boundary used by the Host.
// It deliberately exposes no global connection or transaction constructor.
package storage

import (
	"context"
	"database/sql"
	"errors"
)

var (
	ErrOwnershipLost     = errors.New("storage ownership cannot be confirmed")
	ErrCommitUnknown     = errors.New("storage commit outcome is unknown")
	ErrTransactionClosed = errors.New("storage transaction callback has ended")
	ErrNestedTransaction = errors.New("nested storage transactions are forbidden")
	ErrReadOnly          = errors.New("storage transaction is read-only")
	ErrMigration         = errors.New("storage migration inventory is incompatible")
)

type Ownership struct {
	AppID           string
	StorageIdentity string
	OwnerLineage    string
	HostEpoch       string
	OwnerTerm       int64
}

// Migration IDs are decimal sequence numbers, starting at 1 for each owner.
// Migrate receives the complete ordered inventory, including applied entries.
type Migration struct {
	Owner string
	ID    string
	SQL   string
}

type Row interface{ Scan(...any) error }
type Rows interface {
	Next() bool
	Scan(...any) error
	Err() error
	Close() error
}

// Tx is borrowed for one callback. It must not escape to another goroutine or
// callback. Transaction-control SQL and nested transactions are forbidden.
type Tx interface {
	SourceIdentity() string
	Exec(context.Context, string, ...any) (sql.Result, error)
	Query(context.Context, string, ...any) (Rows, error)
	QueryRow(context.Context, string, ...any) Row
}

type Database interface {
	AppID() string
	Ownership() Ownership
	Read(context.Context, func(context.Context, Tx) error) error
	Write(context.Context, string, func(context.Context, Tx) error) error
	Migrate(context.Context, string, []Migration) error
	Close() error
}
