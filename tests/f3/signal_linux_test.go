//go:build fons_recovery && fons_data && fons_web && linux

package f3_test

import (
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"fons.dev/fons/internal/controlwire"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/testdb"
	"fons.dev/fons/internal/workspace"
	"github.com/jackc/pgx/v5"
)

// Keep an incomplete HTTP header, a partial control frame, an SQL command
// and task scheduling open when the native process receives SIGTERM.
func TestNativeSignal(t *testing.T) {
	bin := fixture(t, "HOST")
	site := t.TempDir()
	ctx := t.Context()
	dsn := testdb.Postgres(t)
	t.Setenv("FONS_PRIMARY", dsn)
	shell := pin(t, "web")
	cfg := obj{"app_id": "signal", "primary": "postgres", "tasks": true, "runtime_dir": shell["path"], "runtime_release": shell["release"]}
	run(t, bin, "", true, cfg, "init", "-root", site)
	p := serve(t, bin, site)
	p.install()
	p.assets()
	saved := p.put("0", "previous")
	p.call("task.grant", obj{"expected_revision": "1", "expires_at_ms": fmt.Sprint(time.Now().Add(time.Hour).UnixMilli())})
	key := obj{"idempotency_key": "signal"}
	first := p.call("task.submit", key)
	p.wait("task.get", first, "state", "succeeded")
	firstEpoch := p.epoch
	operation := p.operation()
	request := obj{"operation_id": operation, "input": obj{"record_id": "hello", "expected_revision": "1", "text": "new"}}
	db, e := pgx.Connect(ctx, dsn)
	must(t, e)
	defer db.Close(context.Background())
	_, e = db.Exec(ctx, "BEGIN; LOCK TABLE example_transform_records,tasks IN ACCESS EXCLUSIVE MODE")
	must(t, e)
	browser, e := net.DialTimeout("tcp", strings.TrimPrefix(p.web, "http://"), time.Second)
	must(t, e)
	defer browser.Close()
	_, e = browser.Write([]byte("GET / HTTP/1.1\r\nHost: " + strings.TrimPrefix(p.web, "http://") + "\r\n"))
	must(t, e)
	slow, e := local.Dial(ctx, workspace.Location(site))
	must(t, e)
	defer slow.Close()
	_, e = slow.Write([]byte{0, 0})
	must(t, e)
	conn, e := local.Dial(ctx, workspace.Location(site))
	must(t, e)
	done := make(chan bool, 1)
	go func() {
		reply, e := controlwire.Call(ctx, conn, "record.put", request)
		done <- e == nil && reply.OK
	}()
	var blocked int
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		must(t, db.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname=current_database()
            AND application_name='fons' AND wait_event_type='Lock'`).Scan(&blocked))
		if blocked >= 2 {
			break
		}
		// pg_stat_activity caches the snapshot for a transaction.
		_, e = db.Exec(ctx, "SELECT pg_stat_clear_snapshot()")
		must(t, e)
		time.Sleep(20 * time.Millisecond)
	}
	if blocked < 2 {
		t.Fatal("missing in-flight work", blocked)
	}
	start := time.Now()
	must(t, p.cmd.Process.Signal(syscall.SIGTERM))
	finished := make(chan error, 1)
	go func() { finished <- p.cmd.Wait() }()
	select {
	case e := <-finished:
		must(t, e)
	case <-time.After(5 * time.Second):
		_ = p.cmd.Process.Kill()
		<-finished
		t.Fatal("SIGTERM exceeded drain budget")
	}
	ms := time.Since(start).Milliseconds()
	if <-done {
		t.Fatal("blocked command reported success")
	}
	_, e = db.Exec(ctx, "ROLLBACK")
	must(t, e)
	if _, e = os.Stat(site + "/shutdown.pending.json"); !os.IsNotExist(e) {
		t.Fatal("unexpected unconfirmed shutdown")
	}
	p = serve(t, bin, site)
	before := p.call("record.get", obj{"record_id": "hello"})["revision"]
	if p.epoch == firstEpoch || before != "1" {
		t.Fatal("incomplete recovery")
	}
	p.call("record.result", obj{"operation_id": saved["operation_id"]})
	if p.call("record.put", request)["outcome"] != "succeeded" || p.call("record.put", request)["outcome"] != "succeeded" {
		t.Fatal("reconciliation failed")
	}
	after := p.call("record.get", obj{"record_id": "hello"})["revision"]
	if after != "2" {
		t.Fatal("replayed write changed revision", after)
	}
	replayed := p.call("task.submit", key)
	effects := p.call("execution.status", obj{})["task_effects"]
	if replayed["task_id"] != first["task_id"] || effects != "1" {
		t.Fatal("duplicate task")
	}
	p.stop()
	report(t, "signal", obj{"signal": "SIGTERM", "elapsed_ms": ms, "blocked_sessions": blocked, "incomplete_control_frame": true,
		"incomplete_http_request": true, "revision_on_restart": before, "revision_after_replay": after, "task_effects": effects})
}
