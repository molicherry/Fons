//go:build fons_data

package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fons.dev/fons/internal/fault"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func denied(t *testing.T, e error) {
	t.Helper()
	if e == nil {
		t.Fatal("expected rejection")
	}
}
func spec(key string) Spec {
	return Spec{Owner: "example", Contract: "count", Version: "1.0.0", Input: json.RawMessage(`{"value":1}`), Scope: "project", Key: key, Initiator: "user:alice", Identity: "user:alice", Resource: json.RawMessage(`{"key":"project"}`), Release: "one", Policy: Local}
}
func queue(t *testing.T, pg bool, path string) (Queue, storage.Database) {
	d, db := testdb.Domain(t, pg, path, Migration(pg), storage.Migration{Owner: "example", ID: "0001", SQL: "CREATE TABLE counter(n INTEGER); INSERT INTO counter VALUES(0)"})
	return Queue{Source: d, Authorize: func(context.Context, storage.Tx, Spec, string) error { return nil }}, db
}
func submit(t *testing.T, q Queue, s Spec) string {
	t.Helper()
	id, e := q.Submit(t.Context(), s)
	must(t, e)
	return id
}
func one(t *testing.T, q Queue) Attempt {
	t.Helper()
	a, e := q.Claim(t.Context())
	must(t, e)
	if a == nil {
		t.Fatal("missing claim")
	}
	return *a
}
func none(t *testing.T, q Queue) {
	t.Helper()
	a, e := q.Claim(t.Context())
	must(t, e)
	if a != nil {
		t.Fatalf("unexpected claim: %s", a.ID)
	}
}
func state(t *testing.T, q Queue, id, want string) Task {
	t.Helper()
	v, e := q.Get(t.Context(), id)
	must(t, e)
	if v.State != want {
		t.Fatalf("task %s got %s (%s), want %s", id, v.State, v.LastError, want)
	}
	t.Logf("task state=%s expected=%s last_error=%s", v.State, want, v.LastError)
	return v
}
func count(c context.Context, tx storage.Tx, t Task) (string, error) {
	_, e := tx.Exec(c, "UPDATE counter SET n=n+1")
	return "counted", e
}

func TestQueue(t *testing.T) {
	for _, pg := range []bool{false, true} {
		t.Run(fmt.Sprint("postgres=", pg), func(t *testing.T) {
			ctx := t.Context()
			q, _ := queue(t, pg, testdb.Location(t, pg))
			now := time.Now()
			q.Clock = func() time.Time { return now }
			revoked, release := false, "one"
			q.Authorize = func(c context.Context, tx storage.Tx, s Spec, p string) error {
				if p != "execute" {
					return nil
				}
				if revoked && s.Identity != "deployment:counter" {
					return fault.New("FORBIDDEN", "revoked")
				}
				if s.Release != release {
					return fault.New("UNSUPPORTED_VERSION", "processor.changed")
				}
				return nil
			}
			original := spec("task")
			id := submit(t, q, original)
			if submit(t, q, original) != id {
				t.Fatal("missing idempotency")
			}
			changed := original
			changed.Input = json.RawMessage(`{}`)
			_, e := q.Submit(ctx, changed)
			denied(t, e)
			revoked = true
			none(t, q)
			state(t, q, id, "blocked")
			deployment := spec("service")
			deployment.Identity = "deployment:counter"
			depID := submit(t, q, deployment)
			a := one(t, q)
			must(t, q.RunLocal(ctx, a, count))
			state(t, q, depID, "succeeded")
			denied(t, q.RunLocal(ctx, a, count))
			denied(t, q.Resume(ctx, id))
			revoked = false
			release = "two"
			denied(t, q.Resume(ctx, id))
			release = "one"
			must(t, q.Resume(ctx, id))
			candidates := make(chan *Attempt, 8)
			for range 8 {
				go func() {
					v, e := q.Claim(ctx)
					if e != nil {
						t.Error(e)
					}
					candidates <- v
				}()
			}
			winners := 0
			for range 8 {
				if v := <-candidates; v != nil {
					winners++
					a = *v
				}
			}
			if winners != 1 {
				t.Fatal("claim winners", winners)
			}
			must(t, q.Checkpoint(ctx, a, json.RawMessage(`{"phase":"claimed"}`)))
			revoked = true
			must(t, q.RunLocal(ctx, a, count))
			state(t, q, id, "blocked")
			testdb.Count(t, q.Source, "SELECT n FROM counter", 1)
			revoked = false
			must(t, q.Resume(ctx, id))
			late := one(t, q)
			now = now.Add(time.Minute)
			_, e = q.RecoverOne(ctx)
			must(t, e)
			state(t, q, id, "retry-wait")
			none(t, q)
			now = now.Add(time.Minute)
			fresh := one(t, q)
			denied(t, q.Checkpoint(ctx, late, json.RawMessage(`{}`)))
			denied(t, q.RunLocal(ctx, late, count))
			must(t, q.RunLocal(ctx, fresh, count))
			state(t, q, id, "succeeded")
			testdb.Count(t, q.Source, "SELECT n FROM counter", 2)
			blocked := submit(t, q, spec("cancel"))
			a = one(t, q)
			must(t, q.Cancel(ctx, blocked))
			state(t, q, blocked, "cancelling")
			must(t, q.RunLocal(ctx, a, count))
			state(t, q, blocked, "cancelled")
			early := submit(t, q, spec("cancel-early"))
			must(t, q.Cancel(ctx, early))
			none(t, q)
			failID := submit(t, q, spec("fail"))
			for n := 1; n <= ex.Attempts; n++ {
				a = one(t, q)
				must(t, q.RunLocal(ctx, a, func(c context.Context, tx storage.Tx, task Task) (string, error) {
					_, err := count(c, tx, task)
					if err != nil {
						return "", err
					}
					return "", errors.New("rollback")
				}))
				none(t, q)
				now = now.Add(time.Minute)
			}
			state(t, q, failID, "failed")
			testdb.Count(t, q.Source, "SELECT n FROM counter", 2)
			testdb.Count(t, q.Source, "SELECT active FROM task_capacity", 0)
			now = now.Add(25 * time.Hour)
			_, e = q.Submit(ctx, original)
			denied(t, e)
			must(t, q.Source.Update(ctx, func(c context.Context, tx storage.Tx) error {
				_, e := tx.Exec(c, "UPDATE task_capacity SET active=4096")
				return e
			}))
			_, e = q.Submit(ctx, spec("overflow"))
			if e == nil || fault.Public(e).Code != "RESOURCE_EXHAUSTED" {
				t.Fatal(e)
			}
		})
	}
}

// File-backed authority lives outside the queue's database and the child
// process. Each Apply appends an independent effect, exposing any double send.
type service struct {
	path string
	die  bool
}

func (s service) TargetRef() string { return "external" }
func (s service) Apply(c context.Context, step Step, _ Spec) (string, error) {
	f, e := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if e != nil {
		return "", e
	}
	if _, e = f.WriteString(step.Key + "\n"); e != nil {
		return "", e
	}
	if e = f.Sync(); e != nil {
		return "", e
	}
	if e = f.Close(); e != nil {
		return "", e
	}
	if s.die {
		os.Exit(89)
	}
	return "", errors.New("lost reply")
}
func (s service) Lookup(c context.Context, step Step) (Evidence, error) {
	data, e := os.ReadFile(s.path)
	if e != nil {
		return Evidence{}, e
	}
	if string(data) != step.Key+"\n" {
		return Evidence{}, errors.New("wrong step key")
	}
	return Evidence{Applied: true, Reference: "target-receipt"}, nil
}
func TestCrashAndExternalReconciliation(t *testing.T) {
	if policy := os.Getenv("FONS_TASK_CHILD"); policy != "" {
		q, _ := queue(t, os.Getenv("FONS_TASK_PG") == "true", os.Getenv("FONS_QUEUE_PATH"))
		a := one(t, q)
		if policy == Local {
			os.Exit(88)
		}
		must(t, q.RunExternal(t.Context(), a, service{os.Getenv("FONS_EFFECT_PATH"), true}))
		t.Fatal("fault missed")
	}
	for _, pg := range []bool{false, true} {
		dbName := map[bool]string{false: "sqlite", true: "postgres"}[pg]
		for _, policy := range []string{Local, Lookup, Manual} {
			t.Run(dbName+"/"+policy, func(t *testing.T) { crashAndReconcile(t, pg, policy) })
		}
	}
}

func crashAndReconcile(t *testing.T, pg bool, policy string) {
	ctx := t.Context()
	path, effects := testdb.Location(t, pg), filepath.Join(t.TempDir(), "remote")
	q, db := queue(t, pg, path)
	s := spec("crash")
	s.Policy = policy
	if policy != Local {
		s.Target = "external"
	}
	id := submit(t, q, s)
	must(t, db.Close())
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCrashAndExternalReconciliation$")
	cmd.Env = append(os.Environ(), "FONS_TASK_CHILD="+policy, "FONS_TASK_PG="+fmt.Sprint(pg), "FONS_QUEUE_PATH="+path, "FONS_EFFECT_PATH="+effects)
	data, e := cmd.CombinedOutput()
	var exit *exec.ExitError
	want := 89
	if policy == Local {
		want = 88
	}
	if !errors.As(e, &exit) || exit.ExitCode() != want {
		t.Fatalf("child missed point: %v %s", e, data)
	}
	q, _ = queue(t, pg, path)
	state(t, q, id, "running")
	recovered, e := q.RecoverOne(ctx)
	must(t, e)
	if recovered != id {
		t.Fatal("not recovered")
	}
	q.Clock = func() time.Time { return time.Now().Add(time.Minute) }
	if policy == Local {
		state(t, q, id, "retry-wait")
		a := one(t, q)
		must(t, q.RunLocal(ctx, a, count))
		testdb.Count(t, q.Source, "SELECT COUNT(DISTINCT host_epoch) FROM task_attempts", 2)
		testdb.Count(t, q.Source, "SELECT n FROM counter", 1)
	} else {
		state(t, q, id, "unknown")
		none(t, q)
		target := service{effects, false}
		if policy == Lookup {
			must(t, q.CheckExternal(ctx, id, target))
		} else {
			denied(t, q.CheckExternal(ctx, id, target))
			denied(t, q.Reconcile(ctx, id, 2, Evidence{Applied: true, Reference: "manual-proof"}))
			must(t, q.Reconcile(ctx, id, 1, Evidence{Applied: true, Reference: "manual-proof"}))
		}
		testdb.Count(t, q.Source, "SELECT COUNT(*) FROM task_reconciliations", 1)
		wire, err := os.ReadFile(effects)
		must(t, err)
		if strings.Count(string(wire), "\n") != 1 {
			t.Fatal("duplicate effect")
		}
		t.Logf("A10-04 P9 policy=%s external_effects=%d", policy, strings.Count(string(wire), "\n"))
	}
	state(t, q, id, "succeeded")
	testdb.Count(t, q.Source, "SELECT active FROM task_capacity", 0)
}
