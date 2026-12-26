//go:build fons_web || fons_data

package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
)

// Only the built-in Web replacement has a fixed owner, no dependencies on
// external state and no side effects before its receipt commits. The caller
// retains its operation lock, admission and source permits until Write returns.
type recordKey struct{}

func RecordCommand(ctx context.Context) context.Context {
	return context.WithValue(ReuseStatements(ctx), recordKey{}, true)
}

const maxRecordsPerCommit = 6

type recordWrite struct {
	ctx        context.Context
	apply      func(context.Context, storage.Tx) error
	turn       chan []*recordWrite // a nonempty group names its leader, nil means done
	selected   bool
	err        error
	panicValue any
}

// These callers already own one of the 16 active source slots. Never wait
// for a batch to fill or start another goroutine. The next caller runs only
// the writes that are already ready when the previous turn ends.
type recordQueue struct {
	mu      sync.Mutex
	busy    bool
	stopped error
	waiting []*recordWrite
}

// PendingRecords reports queued command writers only. Do not count the
// current commit or use the observation to make admission decisions.
func (s *WebStore) PendingRecords() int {
	q := &s.records
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.waiting)
}

func (q *recordQueue) advance() {
	n := min(len(q.waiting), maxRecordsPerCommit)
	q.busy = n != 0
	if n == 0 {
		q.waiting = nil
		return
	}
	group := q.waiting[:n:n]
	q.waiting = q.waiting[n:]
	for _, w := range group {
		w.selected = true
	}
	group[0].turn <- group
}

func (q *recordQueue) enqueue(w *recordWrite, closed <-chan struct{}) ([]*recordWrite, error) {
	q.mu.Lock()
	if q.stopped != nil {
		q.mu.Unlock()
		return nil, q.stopped
	}
	if len(q.waiting) >= 16 {
		q.mu.Unlock()
		return nil, fault.New("RESOURCE_EXHAUSTED", "storage.writers")
	}
	q.waiting = append(q.waiting, w)
	if !q.busy {
		q.advance()
	}
	q.mu.Unlock()

	var err error
	select {
	case group := <-w.turn:
		return group, nil
	case <-w.ctx.Done():
		err = w.ctx.Err()
	case <-closed:
		err = sql.ErrConnDone
	}
	q.mu.Lock()
	if !w.selected {
		for i, x := range q.waiting {
			if x == w {
				copy(q.waiting[i:], q.waiting[i+1:])
				q.waiting[len(q.waiting)-1] = nil
				q.waiting = q.waiting[:len(q.waiting)-1]
				break
			}
		}
		q.mu.Unlock()
		return nil, err
	}
	q.mu.Unlock()
	// The selected callback may already be executing. Never release its
	// authority to commit or claim a rollback until the outcome is known.
	return <-w.turn, nil
}

func (s *WebStore) Write(ctx context.Context, epoch string, fn func(context.Context, storage.Tx) error) error {
	if ctx.Value(recordKey{}) != true || ctx.Value(transactionKey{}) != nil || fn == nil {
		return s.Store.Write(ctx, epoch, fn)
	}
	if epoch != s.own.HostEpoch {
		return storage.ErrOwnershipLost
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	wait, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	w := &recordWrite{ctx: wait, apply: fn, turn: make(chan []*recordWrite, 1)}
	group, err := s.records.enqueue(w, s.closed)
	if err != nil {
		return err
	}
	if len(group) > 0 {
		s.lead(group)
	}
	if w.panicValue != nil {
		panic(w.panicValue)
	}
	return w.err
}

func (s *WebStore) lead(group []*recordWrite) {
	q := &s.records
	// Release every peer even if an unexpected driver panic unwinds the
	// leader. Never acknowledge a callback without a confirmed COMMIT.
	err := storage.ErrCommitUnknown
	defer func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		switch {
		case errors.Is(err, storage.ErrCommitUnknown):
			q.stopped = storage.ErrCommitUnknown
		case errors.Is(err, storage.ErrOwnershipLost):
			q.stopped = storage.ErrOwnershipLost
		}
		for i, w := range group {
			if err != nil {
				w.err = err
			}
			if i != 0 {
				w.turn <- nil
			}
		}
		if q.stopped != nil {
			for _, w := range q.waiting {
				w.err = q.stopped
				w.selected = true
				w.turn <- nil
			}
			q.waiting = nil
		}
		q.advance()
	}()
	first := group[0]
	if len(group) == 1 {
		err = s.Store.Write(first.ctx, s.own.HostEpoch, first.apply)
		return
	}
	// A caller may cancel its own pending work. Once it finishes its
	// savepoint it has entered commit and the other callers still need a
	// bounded physical commit even if the initiating client disconnects.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err = s.Store.Write(ctx, s.own.HostEpoch, func(c context.Context, t storage.Tx) error {
		outer := t.(*transaction)
		for _, w := range group {
			if w.err = w.ctx.Err(); w.err != nil {
				continue
			}
			if _, e := outer.conn.ExecContext(c, "SAVEPOINT record"); e != nil {
				return e
			}
			w.err = w.run(outer)
			if w.err != nil {
				// A storage failure may already have aborted the transaction.
				// In that case never run another member in autocommit mode.
				if _, e := outer.conn.ExecContext(c, "ROLLBACK TO record"); e != nil {
					return e
				}
			}
			if _, e := outer.conn.ExecContext(c, "RELEASE record"); e != nil {
				return e
			}
		}
		return nil
	})
}

func (w *recordWrite) run(outer *transaction) (err error) {
	defer func() {
		if p := recover(); p != nil {
			w.panicValue = p
			err = errors.New("record callback panicked")
		}
	}()
	tx := &transaction{conn: outer.conn, sourceIdentity: outer.sourceIdentity}
	tx.active.Store(true)
	defer tx.finish()
	if err = w.apply(context.WithValue(w.ctx, transactionKey{}, true), tx); err != nil {
		return err
	}
	return w.ctx.Err()
}
