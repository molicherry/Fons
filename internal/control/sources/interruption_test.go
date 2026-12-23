//go:build fons_data

package sources

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

func TestForeignQuotaCannotAuthorize(t *testing.T) {
	ctx := t.Context()
	open, _ := stores(t, false)
	r, _ := open(true)
	register(t, r, "one")
	w, e := r.Domain(ctx, "one")
	must(t, e)
	// A private fixture owned by the primary models a versioned quota.
	p := r.primary
	must(t, p.Update(ctx, func(c context.Context, tx storage.Tx) error {
		_, err := tx.Exec(c, `INSERT INTO module_configs(app_id,module_id,contract_version,config_json,revision,updated_at) VALUES('app','quota','1.0.0','{"quota":1}',1,1)`)
		return err
	}))
	var version int64
	var raw string
	must(t, p.Read(ctx, func(c context.Context, tx storage.Tx) error {
		return tx.QueryRow(c, `SELECT revision,config_json FROM module_configs WHERE app_id='app' AND module_id='quota'`).Scan(&version, &raw)
	}))
	if version != 1 || raw != `{"quota":1}` {
		t.Fatal(version, raw)
	}
	dep := core.Dependency{OwnerID: "quota", ContractID: "quota.get", Kind: "record", Resource: "quota", Version: "1", SourceID: p.ID(), Generation: p.Generation()}
	must(t, p.Update(ctx, func(c context.Context, tx storage.Tx) error {
		_, err := tx.Exec(c, `UPDATE module_configs SET revision=2,config_json='{"quota":0}' WHERE module_id='quota' AND revision=1`)
		return err
	}))
	testCode(t, w.UpdateConstrained(ctx, []core.Dependency{dep}, func(context.Context, storage.Tx) error {
		t.Fatal("a foreign quota selected a target mutation")
		return nil
	}), "INVALID_ARGUMENT")
	count(t, r, "one", 0)
	dep.DisplayOnly = true
	must(t, w.UpdateConstrained(ctx, []core.Dependency{dep}, func(c context.Context, tx storage.Tx) error {
		_, e := tx.Exec(c, `INSERT INTO results(id) VALUES(?)`, "display-label:"+raw)
		return e
	}))
	testdb.Count(t, w, `SELECT COUNT(*) FROM results WHERE id='display-label:{"quota":1}'`, 1)
}

// Interrupt the actual old PG backend between the transaction effect and
// COMMIT. The switch cannot presume rollback or execute the intent on S2.
func TestDisconnectDuringSwitch(t *testing.T) {
	ctx := t.Context()
	open, refs := stores(t, false)
	r, _ := open(true)
	register(t, r, "one")
	register(t, r, "two")
	must(t, r.Rebind(ctx, Change{"bind", writer, "one", 1}))
	observer, e := pgx.Connect(ctx, refs["FONS_SOURCE_ONE"])
	must(t, e)
	defer observer.Close(context.Background())
	w := current(t, r, writer)
	defer w.Release()
	p2, release, done, moved := make(chan int32, 1), make(chan struct{}), make(chan error, 1), make(chan error, 1)
	go func() {
		done <- w.Domain.Update(ctx, func(x context.Context, tx storage.Tx) error {
			if _, e := tx.Exec(x, "INSERT INTO results VALUES(?)", "never-replayed"); e != nil {
				return e
			}
			var pid int32
			if e := tx.QueryRow(x, "SELECT pg_backend_pid()").Scan(&pid); e != nil {
				return e
			}
			p2 <- pid
			select {
			case <-release:
				return nil
			case <-x.Done():
				return x.Err()
			}
		})
	}()
	var pid int32
	select {
	case pid = <-p2:
	case e = <-done:
		t.Fatal(e)
	}
	change := Change{"switch", writer, "two", 2}
	go func() { moved <- r.Rebind(ctx, change) }()
	select {
	case e = <-moved:
		t.Fatal("early rebind", e)
	case <-time.After(30 * time.Millisecond):
	}
	var stopped bool
	must(t, observer.QueryRow(ctx, "SELECT pg_terminate_backend($1,1000)", pid).Scan(&stopped))
	close(release)
	if !stopped {
		t.Fatal("old connection still alive")
	}
	testCode(t, <-done, "COMMIT_UNKNOWN")
	testCode(t, <-moved, "COMMIT_UNKNOWN")
	_, e = r.Acquire(ctx, writer)
	testCode(t, e, "COMMIT_UNKNOWN")
	count(t, r, "two", 0)
	status, e := r.Status(ctx)
	must(t, e)
	for _, info := range status.Sources {
		if info.ID == "one" && info.State != "pending-reconcile" {
			t.Fatal(status)
		}
	}
	// Refresh repeats the full tuple/ownership and exclusive transaction
	// barrier on S1. Only after it resolves can absence be checked reliably.
	must(t, r.Refresh(ctx, "one"))
	testCode(t, w.Domain.Check(ctx), "NOT_READY")
	count(t, r, "one", 0)
	must(t, r.Rebind(ctx, change))
	count(t, r, "two", 0)
}
