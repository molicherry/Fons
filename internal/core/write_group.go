//go:build fons_data

package core

import (
	"context"
	"slices"
	"sync"
	"time"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
)

// WriteGroups belongs to one ordered stream. It schedules only callers
// already waiting on the source budget. It never waits to fill a group.
type WriteGroups struct {
	mu      sync.Mutex
	slots   chan struct{}
	active  map[string]bool
	waiting []*groupWrite
}

func NewWriteGroups(slots chan struct{}) *WriteGroups {
	return &WriteGroups{slots: slots, active: make(map[string]bool)}
}

type groupWrite struct {
	storage.GroupMember
	domain            *Domain
	key               string
	turn              chan bool // true confers leadership, false delivers a peer's result
	leading, selected bool
}

// WithWriteGroups is restricted to whole-resource replacements with no
// external effects. The owner supplies the canonical, validated target.
// Two transactions must never acquire each other's targets after one of
// them has obtained the common stream lock.
func (d *Domain) WithWriteGroups(q *WriteGroups, target func() string) *Domain {
	scoped := d.WithWriteLimit(q.slots)
	writer, ok := d.db.(storage.GroupWriter)
	if !ok {
		return scoped
	}
	scoped.coordinate = func(c context.Context, d *Domain, fn func(context.Context, storage.Tx) error) error {
		w := &groupWrite{domain: d, key: target(), GroupMember: storage.GroupMember{Context: c, Apply: fn}}
		if w.key == "" {
			return fault.New("INVALID_ARGUMENT", "source.write-target")
		}
		group, err := q.enter(w, writer)
		if err != nil {
			return err
		}
		if group != nil {
			q.run(writer, group)
		}
		if w.Panic != nil {
			panic(w.Panic)
		}
		return w.Err
	}
	return scoped
}

// Only one caller competes for the next slot. Preserve FIFO per target,
// but a blocked hot record must not prevent use of the other slot.
func (q *WriteGroups) wake() {
	if len(q.waiting) == 0 || q.waiting[0].leading {
		return
	}
	for i, w := range q.waiting {
		if !q.active[w.key] {
			copy(q.waiting[1:i+1], q.waiting[:i])
			q.waiting[0] = w
			w.leading = true
			w.turn <- true
			return
		}
	}
}

func (q *WriteGroups) enter(w *groupWrite, writer storage.GroupWriter) ([]*groupWrite, error) {
	q.mu.Lock()
	if len(q.waiting) == 0 && !q.active[w.key] {
		select {
		case q.slots <- struct{}{}:
			q.active[w.key] = true
			q.mu.Unlock()
			return []*groupWrite{w}, nil
		default:
		}
	}
	select {
	case w.domain.budget.queued <- struct{}{}:
	default:
		q.mu.Unlock()
		return nil, fault.New("RESOURCE_EXHAUSTED", "source.queue")
	}
	w.turn = make(chan bool, 1)
	q.waiting = append(q.waiting, w)
	q.wake()
	q.mu.Unlock()

	select {
	case lead := <-w.turn:
		if !lead {
			return nil, nil
		}
		select {
		case q.slots <- struct{}{}:
			return q.take(w, writer.SlowCommits()), nil
		case <-w.Context.Done():
		}
	case <-w.Context.Done():
	}

	q.mu.Lock()
	if w.selected {
		q.mu.Unlock()
		// The callback may already have completed its savepoint. Hold
		// authority, operation locks and the gate through physical COMMIT.
		<-w.turn
		return nil, nil
	}
	i := slices.Index(q.waiting, w)
	q.waiting = slices.Delete(q.waiting, i, i+1)
	<-w.domain.budget.queued
	q.wake()
	q.mu.Unlock()
	return nil, w.Context.Err()
}

func (q *WriteGroups) take(first *groupWrite, slow bool) []*groupWrite {
	q.mu.Lock()
	defer q.mu.Unlock()
	<-first.domain.budget.queued
	first.selected = true
	q.active[first.key] = true
	group := []*groupWrite{first}
	// Individual transactions let both publishers prepare work in
	// parallel. Share a COMMIT only under sustained storage pressure
	// or when the publisher queue has consumed every waiting seat.
	share := slow || len(q.waiting) == cap(first.domain.budget.queued)
	// Run short or nearly expired calls individually. Otherwise use
	// the earliest deadline so no caller lends time to another.
	cutoff := time.Now().Add(transactionTimeout / 2)
	if end, _ := first.Context.Deadline(); share && end.After(cutoff) {
		for _, w := range q.waiting[1:] {
			end, _ := w.Context.Deadline()
			if len(group) == storage.MaxWriteGroup || w.domain.physical != first.domain.physical || q.active[w.key] || !end.After(cutoff) {
				break
			}
			w.selected = true
			q.active[w.key] = true
			group = append(group, w)
		}
	}
	q.waiting = slices.Delete(q.waiting, 0, len(group))
	q.wake()
	return group
}

func (q *WriteGroups) run(writer storage.GroupWriter, group []*groupWrite) {
	first := group[0]
	d := first.domain
	err := storage.ErrCommitUnknown
	defer func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		for i, w := range group {
			delete(q.active, w.key)
			if err != nil {
				w.Err = err
			}
			if i != 0 {
				<-w.domain.budget.queued
				w.turn <- false
			}
		}
		<-q.slots
		q.wake()
	}()
	if len(group) == 1 {
		err = d.execute(first.Context, func(c context.Context) error {
			return d.db.Write(c, d.Ownership().HostEpoch, first.Apply)
		})
		return
	}
	var end time.Time
	members := make([]*storage.GroupMember, len(group))
	for i, w := range group {
		if t, _ := w.Context.Deadline(); end.IsZero() || t.Before(end) {
			end = t
		}
		apply := w.Apply
		w.Apply = func(c context.Context, t storage.Tx) error {
			if e := w.domain.ready(); e != nil {
				return e
			}
			return apply(context.WithValue(c, transactionScope{}, true), t)
		}
		members[i] = &w.GroupMember
	}
	// Each member retains its own cancellation. Disconnecting one
	// caller cannot cancel a peer's COMMIT. execute also enforces the
	// ordinary three-second transaction deadline.
	ctx, cancel := context.WithDeadline(context.Background(), end)
	defer cancel()
	// Binding validity is specific to each caller, including the leader.
	// Only physical source state and ownership apply to the whole group.
	source := &Domain{physical: d.physical}
	err = source.execute(ctx, func(c context.Context) error {
		return writer.WriteGroup(c, d.Ownership().HostEpoch, members)
	})
}
