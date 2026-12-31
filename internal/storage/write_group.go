//go:build fons_data

package storage

import "context"

// GroupMember borrows its own transaction view. An individual error
// indicates a rolled back savepoint. No member is confirmed until
// WriteGroup itself succeeds.
type GroupMember struct {
	Context context.Context
	Apply   func(context.Context, Tx) error
	Err     error
	Panic   any
}

const (
	PressureWriteGroup = 4
	MaxWriteGroup      = 6
)

// GroupWriter is an optional capability for pre-admitted, independent
// operations on one physical store. It is not part of the public SDK.
type GroupWriter interface {
	// WriteGroupLimit is a nonblocking hint from confirmed writes on this
	// store. A full queue can still admit up to PressureWriteGroup.
	WriteGroupLimit() int
	WriteGroup(context.Context, string, []*GroupMember) error
}
