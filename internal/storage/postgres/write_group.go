//go:build fons_data

package postgres

import (
	"context"
	"errors"
	"math/bits"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
)

var _ storage.GroupWriter = (*Store)(nil)

// One bit per confirmed physical COMMIT containing a record receipt.
// Ignore time spent planning, waiting for a stream lock or applying SQL.
// An isolated outlier in the last eight commits does not justify holding
// the stream through additional savepoints on a fast store.
func (s *Store) SlowCommits() bool {
	return bits.OnesCount8(uint8(s.commitHistory.Load())) >= 2
}

func (s *Store) observeCommit(ticks, frequency int64) {
	if ticks <= 0 || frequency <= 1000 {
		return
	}
	// At least one millisecond, including non-integral ticks per ms.
	var slow uint32
	if ticks > (frequency-1)/1000 {
		slow = 1
	}
	for {
		prior := s.commitHistory.Load()
		next := (prior<<1 | slow) & 0xff
		if prior == next || s.commitHistory.CompareAndSwap(prior, next) {
			return
		}
	}
}

// WriteGroup uses the same keeper, ownership row and synchronous COMMIT
// as Write. Savepoints are private to this adapter. Each SAVEPOINT shadows
// the previous one until the bounded outer COMMIT or ROLLBACK.
func (s *Store) WriteGroup(ctx context.Context, epoch string, group []*storage.GroupMember) error {
	if len(group) < 2 || len(group) > storage.MaxWriteGroup {
		return fault.New("INVALID_ARGUMENT", "transaction.group-size")
	}
	for _, w := range group {
		if w == nil || w.Context == nil || w.Apply == nil || w.Err != nil || w.Panic != nil {
			return fault.New("INVALID_ARGUMENT", "transaction.group-member")
		}
	}
	return s.Write(ctx, epoch, func(c context.Context, t storage.Tx) error {
		outer := t.(*transaction)
		for _, w := range group {
			if w.Context.Value(transactionKey{}) != nil {
				w.Err = storage.ErrNestedTransaction
				continue
			}
			if w.Err = w.Context.Err(); w.Err != nil {
				continue
			}
			if _, err := outer.raw.ExecContext(c, "SAVEPOINT fons_member"); err != nil {
				return err
			}
			child := &transaction{raw: outer.raw, identity: outer.identity, scope: new(byte), physical: c}
			w.Err = applyMember(c, child, w)
			if w.Err != nil {
				if errors.Is(w.Err, storage.ErrOwnershipLost) || errors.Is(w.Err, storage.ErrCommitUnknown) {
					return w.Err
				}
				if _, err := outer.raw.ExecContext(c, "ROLLBACK TO fons_member"); err != nil {
					return err
				}
				continue
			}
			outer.receipts += child.receipts
		}
		return nil
	})
}

func applyMember(physical context.Context, t *transaction, w *storage.GroupMember) (err error) {
	defer t.closed.Store(true)
	defer func() {
		if p := recover(); p != nil {
			w.Panic = p
			err = errors.New("group callback panicked")
		}
	}()
	deadline, _ := physical.Deadline()
	c, cancel := context.WithDeadline(w.Context, deadline)
	defer cancel()
	if err = c.Err(); err != nil {
		return err
	}
	if err = w.Apply(context.WithValue(c, transactionKey{}, true), t); err != nil {
		return known(err)
	}
	return c.Err()
}

// Cancelling an in-flight SQL statement can destroy the pgx connection.
// Observe individual cancellation at statement and savepoint boundaries,
// keeping the driver on the shared transaction's bounded context.
func (t *transaction) statementContext(c context.Context) context.Context {
	if t.physical != nil && c.Err() == nil {
		return t.physical
	}
	return c
}
