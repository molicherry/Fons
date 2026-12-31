//go:build fons_data

package core

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
)

// Stop at physical commit, after all callbacks have run. The actual
// savepoint and server failure tests run against PostgreSQL separately.
type groupFixture struct {
	storage.Database
	limit  int
	ready  chan int
	commit chan error
	check  func(context.Context, []*storage.GroupMember)
}

func (f *groupFixture) WriteGroupLimit() int {
	if f.limit == 0 {
		return storage.PressureWriteGroup
	}
	return f.limit
}
func (f *groupFixture) Ownership() storage.Ownership {
	return storage.Ownership{AppID: "one", StorageIdentity: "main", HostEpoch: "current"}
}
func (f *groupFixture) Write(c context.Context, _ string, fn func(context.Context, storage.Tx) error) error {
	if err := fn(c, nil); err != nil {
		return err
	}
	f.ready <- 1
	return <-f.commit
}
func (f *groupFixture) WriteGroup(c context.Context, _ string, g []*storage.GroupMember) error {
	if f.check != nil {
		f.check(c, g)
	}
	for _, m := range g {
		m.Err = m.Apply(m.Context, nil)
	}
	f.ready <- len(g)
	return <-f.commit
}

func TestWriteGroupPressure(t *testing.T) {
	for _, tc := range []struct {
		name            string
		n               int
		limit           int
		first, physical int
	}{
		{"fast", 31, 1, 1, 31},
		{"slow", 8, 4, 4, 2},
		{"full", 32, 1, 4, 29},
		{"stalled", 8, 6, 6, 2},
		{"stalled-full", 32, 6, 6, 6},
		{"oversized", 13, 99, 6, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := &groupFixture{limit: 1, ready: make(chan int, tc.n), commit: make(chan error)}
				close(f.commit)
				d, err := NewAdmission(f).Attach("primary", f)
				if err != nil {
					t.Fatal(err)
				}
				slots := make(chan struct{}, 2)
				q := NewWriteGroups(slots)
				for range cap(slots) {
					slots <- struct{}{}
				}
				done := make(chan error, tc.n)
				for i := range tc.n {
					go func() {
						scoped := d.WithWriteGroups(q, func() string { return string(rune('a' + i)) })
						done <- scoped.Update(t.Context(), func(context.Context, storage.Tx) error { return nil })
					}()
				}
				synctest.Wait()
				if len(q.waiting) != tc.n {
					t.Fatal("missing waiters", len(q.waiting))
				}
				// Pressure can change while waiting. Sample at the grant.
				// Keep one permit occupied for a deterministic drain.
				f.limit = tc.limit
				<-slots
				synctest.Wait()
				if len(done) != tc.n || len(f.ready) != tc.physical || <-f.ready != tc.first {
					t.Fatal("wrong physical drain", len(done), len(f.ready))
				}
				for range tc.n {
					if err := <-done; err != nil {
						t.Fatal(err)
					}
				}
				if len(q.active)+len(q.waiting)+len(d.budget.queued) != 0 || len(slots) != 1 {
					t.Fatal("admission leak")
				}
			})
		})
	}
}

func TestWriteGroupBarrier(t *testing.T) {
	for _, tc := range []struct {
		name   string
		finish error
		code   string
	}{
		{"confirmed", nil, ""}, {"unknown", storage.ErrCommitUnknown, "COMMIT_UNKNOWN"},
		{"lost", storage.ErrOwnershipLost, "OWNERSHIP_LOST"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := &groupFixture{ready: make(chan int, 4), commit: make(chan error)}
				a := NewAdmission(f)
				d, err := a.Attach("primary", f)
				if err != nil {
					t.Fatal(err)
				}
				slots := make(chan struct{}, 2)
				q := NewWriteGroups(slots)
				for range cap(slots) {
					slots <- struct{}{}
				}
				op := func(ctx context.Context, k string, invalid func() error) chan error {
					done := make(chan error, 1)
					scoped := d.WithWriteGroups(q, func() string { return k })
					if invalid != nil {
						scoped = scoped.Lease(invalid)
					}
					go func() {
						done <- scoped.Update(ctx, func(c context.Context, _ storage.Tx) error {
							if !errors.Is(d.Update(c, nil), storage.ErrNestedTransaction) {
								t.Error("missing transaction scope")
							}
							return c.Err()
						})
					}()
					synctest.Wait()
					return done
				}
				first, stopFirst := context.WithCancel(t.Context())
				defer stopFirst()
				peer, stopPeer := context.WithCancel(t.Context())
				defer stopPeer()
				stale := false
				one := op(first, "a", nil)
				two := op(peer, "b", nil)
				three := op(t.Context(), "c", func() error {
					if stale {
						return fault.New("STALE_PLAN", "binding.changed")
					}
					return nil
				})
				// The first group reserves b. A second publisher must
				// not lock the same row and then wait on that group.
				later := op(t.Context(), "b", nil)
				stale = true
				if len(d.budget.queued) != 4 || len(d.budget.active) != 0 {
					t.Fatal("queue accounting")
				}
				<-slots
				synctest.Wait()
				if got := <-f.ready; got != 3 {
					t.Fatal("unexpected group", got)
				}
				<-slots
				stopFirst()
				stopPeer()
				synctest.Wait()
				if len(one)+len(two)+len(three)+len(later)+len(f.ready) != 0 || len(d.budget.queued) != 3 || len(d.budget.active) != 1 || len(a.host.active) != 1 {
					t.Fatal("reply, conflict or permits escaped before commit")
				}
				f.commit <- tc.finish
				synctest.Wait()
				if tc.finish == nil {
					if <-one != nil || <-two != nil || fault.Public(<-three).Code != "STALE_PLAN" || <-f.ready != 1 {
						t.Fatal("per-member lease or confirmation")
					}
					f.commit <- nil
					if e := <-later; e != nil {
						t.Fatal(e)
					}
				} else {
					for _, ch := range []chan error{one, two, three, later} {
						if len(ch) != 1 || fault.Public(<-ch).Code != tc.code {
							t.Fatal("lost physical failure", tc.code)
						}
					}
					if !a.pending.Load() && !a.blocked.Load() {
						t.Fatal("source reopened after unconfirmed commit")
					}
				}
				synctest.Wait()
				if len(f.ready)+len(q.active)+len(q.waiting)+len(slots)+len(d.budget.queued)+len(d.budget.active)+len(a.host.active) != 0 {
					t.Fatal("write group leaked admission")
				}
			})
		})
	}
}

func TestWriteGroupBackpressure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &groupFixture{ready: make(chan int, 32), commit: make(chan error, 32)}
		d, err := NewAdmission(f).Attach("primary", f)
		if err != nil {
			t.Fatal(err)
		}
		slots := make(chan struct{}, 2)
		q := NewWriteGroups(slots)
		for range cap(slots) {
			slots <- struct{}{}
		}
		run := func(c context.Context, key string) error {
			return d.WithWriteGroups(q, func() string { return key }).Update(c, func(context.Context, storage.Tx) error { return nil })
		}
		results := make(chan error, 32)
		canceled, cancel := context.WithCancel(t.Context())
		for i := range cap(d.budget.queued) {
			c := t.Context()
			if i%2 == 0 {
				c = canceled
			}
			go func() { results <- run(c, string(rune('a'+i))) }()
			synctest.Wait()
		}
		if e := run(t.Context(), "extra"); e == nil || fault.Public(e).Reason != "source.queue" {
			t.Fatal("overflow", e)
		}
		cancel()
		synctest.Wait()
		for range 16 {
			if e := <-results; !errors.Is(e, context.Canceled) {
				t.Fatal(e)
			}
		}
		for range 16 {
			f.commit <- nil
		}
		<-slots
		<-slots
		synctest.Wait()
		if len(results) != 16 || len(q.active)+len(q.waiting)+len(slots)+len(d.budget.queued) != 0 {
			t.Fatal("failure to drain")
		}
		for range 16 {
			if e := <-results; e != nil {
				t.Fatal(e)
			}
		}
		var total int
		for len(f.ready) > 0 {
			n := <-f.ready
			if n > storage.MaxWriteGroup {
				t.Fatal("oversized group", n)
			}
			total += n
		}
		if total != 16 {
			t.Fatal("unexpected physical membership", total)
		}
	})
}

func TestWriteGroupIndependence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &groupFixture{ready: make(chan int, 8), commit: make(chan error, 8)}
		d, err := NewAdmission(f).Attach("primary", f)
		if err != nil {
			t.Fatal(err)
		}
		slots := make(chan struct{}, 2)
		q := NewWriteGroups(slots)
		order := make(chan string, 8)
		start := func(lease *Domain, key, name string, lifetime time.Duration) chan error {
			done := make(chan error, 1)
			go func() {
				ctx, cancel := context.WithTimeout(t.Context(), lifetime)
				defer cancel()
				done <- lease.WithWriteGroups(q, func() string { return key }).Update(ctx, func(c context.Context, _ storage.Tx) error {
					order <- name
					return c.Err()
				})
			}()
			synctest.Wait()
			return done
		}
		// Three writes to one target retain order. A different target
		// can reach a free permit without acquiring any of their rows.
		a := start(d, "a", "a1", time.Second)
		b := start(d, "a", "a2", time.Second)
		c := start(d, "a", "a3", time.Second)
		x := start(d, "x", "x", time.Second)
		if len(order) != 2 || <-order != "a1" || <-order != "x" || len(q.waiting) != 2 {
			t.Fatal("hot target blocked unrelated writes or lost order")
		}
		for range 4 {
			f.commit <- nil
		}
		synctest.Wait()
		if <-a != nil || <-b != nil || <-c != nil || <-x != nil || <-order != "a2" || <-order != "a3" {
			t.Fatal("hot target lost commit or order")
		}
		for range 4 {
			if <-f.ready != 1 {
				t.Fatal("shared a target")
			}
		}

		// Queue one group while both permits are busy. Expire only
		// the leader's lease. A short third call must run separately.
		for range cap(slots) {
			slots <- struct{}{}
		}
		expired := false
		lease := d.Lease(func() error {
			if expired {
				return fault.New("STALE_PLAN", "binding.changed")
			}
			return nil
		})
		leader := start(lease, "a", "stale", 3*time.Second)
		peer := start(d, "b", "valid", 2*time.Second)
		short := start(d, "c", "short", 100*time.Millisecond)
		expired = true
		want := time.Now().Add(2 * time.Second)
		f.check = func(ctx context.Context, g []*storage.GroupMember) {
			if end, _ := ctx.Deadline(); len(g) != 2 || !end.Equal(want) {
				t.Error("wrong physical deadline or group size", end, len(g))
			}
		}
		<-slots
		f.commit <- nil
		f.commit <- nil
		synctest.Wait()
		if e := <-leader; e == nil || fault.Public(e).Code != "STALE_PLAN" || <-peer != nil || <-short != nil {
			t.Fatal("lease failure escaped its member")
		}
		if <-f.ready != 2 || <-f.ready != 1 || len(order) != 2 || <-order != "valid" || <-order != "short" {
			t.Fatal("deadline isolation or stale callback")
		}
		<-slots
	})
}
