//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/postgres"
	"fons.dev/fons/internal/testdb"
)

func fixtureHost(t *testing.T) string {
	t.Helper()
	if path := os.Getenv("FONS_F3_HOST"); path != "" {
		return path
	}
	path := filepath.Join(t.TempDir(), "host.exe")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-tags", "fons_data,fons_web", "-o", path, "../../cmd/fons-workspace")
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatal(e, string(b))
	}
	return path
}

func backupRequest(t *testing.T, root string) RecoveryRequest {
	t.Helper()
	t.Setenv("FONS_RECOVERY_KEY", core.Identity()+core.Identity())
	return RecoveryRequest{Root: root, Bundle: filepath.Join(t.TempDir(), "set"), Host: fixtureHost(t), KeyID: "recovery.1", Operation: "test.1", Stopped: true}
}
func verifyRequest(r RecoveryRequest, pin string) RecoveryRequest {
	return RecoveryRequest{Bundle: r.Bundle, KeyID: r.KeyID, Pin: pin, Host: r.Host}
}
func newBranch(t *testing.T, r RecoveryRequest) RecoveryRequest {
	t.Helper()
	r.Root = filepath.Join(t.TempDir(), "branch")
	r.Stopped = true
	r.Operation = core.Identity()
	return r
}
func readConfig(t *testing.T, dir string) (v Config) {
	t.Helper()
	b, e := os.ReadFile(filepath.Join(dir, "workspace.json"))
	if e != nil || jsonwire.StrictDecode(b, &v) != nil {
		t.Fatal(e)
	}
	return
}
func mustRecovery(t *testing.T, action string, r RecoveryRequest) RecoveryReport {
	t.Helper()
	j := recoveryJob{RecoveryRequest: r}
	report, e := j.run(t.Context(), action)
	if e != nil {
		t.Fatalf("%s: %s %v", action, fault.Public(e).Reason, e)
	}
	return report
}

func TestJointRecoverySQL(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) { exerciseRecovery(t, driver, false) })
	}
}
func TestJointRecoveryRedis(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) { exerciseRecovery(t, driver, true) })
	}
}
func exerciseRecovery(t *testing.T, driver string, withRedis bool) {
	ctx := t.Context()
	root := t.TempDir()
	req := backupRequest(t, root)
	primary, source := "", testdb.Postgres(t)
	t.Setenv("FONS_SOURCE_EXTRA", source)
	if driver == "postgres" {
		primary = testdb.Postgres(t)
		t.Setenv("FONS_PRIMARY", primary)
	}
	var cache, facts *testdb.Redis
	if withRedis {
		cache = testdb.StartRedis(t, "cache")
		facts = testdb.StartRedis(t, "facts")
		t.Setenv("FONS_CACHE", cache.URL)
		t.Setenv("FONS_FACTS", facts.URL)
	}
	cfg, e := Init(ctx, root, Config{App: "joint", Driver: driver, Sources: true, Events: true, Tasks: true, Cache: withRedis, Facts: withRedis})
	if e != nil {
		t.Fatal(e)
	}
	op, stop := start(t, root, cfg)
	if _, e = RunRecovery(ctx, "backup", req); e == nil || fault.Public(e).Code != "OWNERSHIP_LOST" {
		t.Fatal("live host", e)
	}
	op.call("source.register", args{"source_id": "extra", "connection_ref": "FONS_SOURCE_EXTRA", "operation_id": "new.extra"})
	first := op.save("doc", "0", "primary value")
	op.bind(records.Owner, records.ID, "extra", "1")
	second := op.save("doc", "0", "extra value")
	op.save("doc", "1", "second <line>\n中")
	stale := op.newOp()
	sampleTask(t, op)
	op.wait("event.status", args{"source_id": "primary"}, "acknowledged_sequence", "1")
	op.wait("event.status", args{"source_id": "extra"}, "acknowledged_sequence", "2")
	put := args{"operation_id": "deposit", "key": "one", "expected_revision": "0", "value": args{"amount": 17}}
	var writer string
	if withRedis {
		st := op.call("facts.status", args{})
		op.call("facts.open", args{"storage_identity": st["storage_identity"], "writers_stopped": true, "reconciled": true})
		op.call("facts.put", put)
		writer = op.call("facts.inspect", args{})["previous_writer"].(string)
		cache.Kill() // loss of a projection never prevents a recovery point
	}
	stop()
	report := mustRecovery(t, "backup", req)
	if report.EventEffects != 3 || report.TaskEffects != 1 || len(report.Databases) != 2 || report.Databases[1].Receipts != 2 {
		t.Fatal("inconsistent source totals", report)
	}
	verify := verifyRequest(req, report.Pin)
	t.Setenv("FONS_PRIMARY", "")
	t.Setenv("FONS_SOURCE_EXTRA", "")
	t.Setenv("FONS_FACTS", "")
	mustRecovery(t, "verify", verify) // offline verification opens no service

	target := newBranch(t, verify)
	if withRedis {
		t.Setenv("FONS_FACTS", testdb.StartRedis(t, "facts").URL)
		cache.Start()
	}
	if primary != "" {
		t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
	}
	oldSource := source
	source = testdb.Postgres(t)
	t.Setenv("FONS_SOURCE_EXTRA", source)
	restored := mustRecovery(t, "restore", target)
	checkPublished(t, target, restored)
	own := restored.Restored
	if own == nil || own.Term != 1 || own.Epoch == report.Original.Epoch || own.Lineage == report.Original.Lineage || !restored.RenewGrant {
		t.Fatal("authority reused")
	}
	if _, e = RunRecovery(ctx, "restore", target); e == nil {
		t.Fatal("existing target adopted")
	}
	if _, e = postgres.OpenSource(ctx, source, report.Original.For(cfg.App, cfg.StorageID), report.Databases[1].Ref.Storage, false); !errors.Is(e, postgres.ErrIdentity) {
		t.Fatal("old authority", e)
	}
	v := readConfig(t, target.Root)
	if v.RecoveryLineage != own.Lineage {
		t.Fatal("bootstrap lineage")
	}
	if driver == "sqlite" {
		if e := checkLocalOwner(ctx, Location(target.Root), cfg); !errors.Is(e, storage.ErrOwnershipLost) {
			t.Fatal("old SQLite bootstrap accepted", e)
		}
	}
	if driver == "postgres" {
		if h, e := open(ctx, root, cfg, false, "127.0.0.1:0"); e == nil {
			h.close()
			t.Fatal("v1 root took ownership of v2 service")
		}
		assertEpoch(t, os.Getenv("FONS_PRIMARY"), own.Epoch)
		// The physical ID is preserved. A pointer to the original PG
		// database must be rejected before the old epoch can change.
		current := os.Getenv("FONS_PRIMARY")
		t.Setenv("FONS_PRIMARY", primary)
		if h, e := open(ctx, target.Root, v, false, ""); e == nil {
			h.close()
			t.Fatal("old branch accepted")
		}
		assertEpoch(t, primary, report.Original.Epoch)
		t.Setenv("FONS_PRIMARY", current)
	}
	fresh, done := start(t, target.Root, v)
	if fresh.h.raw.Ownership().HostEpoch == own.Epoch {
		t.Fatal("startup without takeover")
	}
	if fresh.call("record.window", args{})["window_epoch"] == stale[:32] {
		t.Fatal("unrotated command window")
	}
	fresh.reject("record.put", args{"operation_id": stale, "input": args{"record_id": "doc", "expected_revision": "2", "text": "late"}}, "CONFLICT")
	for _, r := range []struct {
		input args
		value string
	}{{first, "PRIMARY VALUE"}, {second, "EXTRA VALUE"}} {
		result := fresh.call("record.result", args{"operation_id": r.input["operation_id"]})
		if result["value"].(args)["text"] != r.value {
			t.Fatal("old receipt", result)
		}
	}
	if withRedis {
		fresh.wait("cache.get", args{"record_id": "doc"}, "cached", true)
		st := fresh.call("facts.inspect", args{})
		if st["previous_writer"] == writer || st["attached"] != false {
			t.Fatal("writer not rotated")
		}
		fresh.reject("facts.put", put, "NOT_READY")
		if r := fresh.call("facts.review", args{"previous_writer": st["previous_writer"], "operation_id": "deposit"}); r["revision"] != "1" {
			t.Fatal(r)
		}
		fresh.call("facts.open", args{"storage_identity": st["storage_identity"], "previous_writer": st["previous_writer"], "writers_stopped": true, "reconciled": true})
		if r := fresh.call("facts.put", put); r["revision"] != "1" {
			t.Fatal("duplicate Redis effect")
		}
	}
	fresh.reject("task.submit", args{"idempotency_key": "another"}, "FORBIDDEN")
	status := fresh.call("execution.status", args{})
	if status["task_effects"] != "1" || status["event_effects"] != "3" || status["grant_expires_at_ms"] != "0" {
		t.Fatal(status)
	}
	fresh.call("task.grant", args{"expected_revision": status["grant_revision"], "expires_at_ms": decimal(time.Now().Add(time.Hour).UnixMilli())})
	fresh.wait("task.get", fresh.call("task.submit", args{"idempotency_key": "another"}), "state", "succeeded")
	fresh.save("doc", "2", "after")
	fresh.wait("event.status", args{"source_id": "extra"}, "acknowledged_sequence", "1")
	done()
	// A second branch must retain receipts from both prior windows.
	req.Root = target.Root
	req.Bundle = filepath.Join(t.TempDir(), "second")
	req.Operation = "test.2"
	secondReport := mustRecovery(t, "backup", req)
	if len(secondReport.Databases[1].Windows) != 2 || secondReport.EventEffects != 4 || secondReport.TaskEffects != 2 {
		t.Fatal("history lost", secondReport)
	}
	again := newBranch(t, verifyRequest(req, secondReport.Pin))
	if withRedis {
		t.Setenv("FONS_FACTS", testdb.StartRedis(t, "facts").URL)
	}
	if primary != "" {
		t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
	}
	t.Setenv("FONS_SOURCE_EXTRA", testdb.Postgres(t))
	mustRecovery(t, "restore", again)
	secondCopy, finish := start(t, again.Root, readConfig(t, again.Root))
	secondCopy.call("record.result", args{"operation_id": second["operation_id"]})
	finish()
	// Prior deployment remains runnable with its own original services.
	t.Setenv("FONS_PRIMARY", primary)
	t.Setenv("FONS_SOURCE_EXTRA", oldSource)
	if withRedis {
		t.Setenv("FONS_FACTS", facts.URL)
	}
	original, halt := start(t, root, cfg)
	if got := original.call("record.get", args{"record_id": "doc"}); got["revision"] != "2" {
		t.Fatal("original modified", got)
	}
	halt()
	t.Logf("primary=%s redis=%t independent restores=2 original=2 branch=3 events=4 tasks=2", driver, withRedis)
}
func assertEpoch(t *testing.T, dsn, want string) {
	t.Helper()
	ctx := t.Context()
	c, e := pgx.Connect(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close(context.Background())
	var epoch string
	if e = c.QueryRow(ctx, "SELECT host_epoch FROM fons_ownership").Scan(&epoch); e != nil || epoch != want {
		t.Fatal("old epoch changed", e)
	}
}
