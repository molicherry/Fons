//go:build fons_web && fons_data && fons_recovery && linux

package f2_test

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/storage/sqlite"
	"fons.dev/fons/internal/workspace"
)

const putPath = "commands/example.transform.put"

type savedPut struct {
	id, op, want string
	body         []byte
}

func remember(t *testing.T, d driver, index int) savedPut {
	t.Helper()
	r := savedPut{id: fmt.Sprintf("restart-%d", index), op: d.window + core.Identity()}
	text := fmt.Sprintf("%04d", index) + strings.Repeat("a", 1020)
	r.want = strings.ToUpper(text)
	var err error
	r.body, err = json.Marshal(object{
		"operation_id": r.op, "contract_version": "1.0.0",
		"expected_bindings": object{"workspace.editor": d.revision},
		"input":             object{"record_id": r.id, "expected_revision": "0", "text": text},
	})
	must(t, err)
	return r
}

// Only an authenticated lookup for this exact operation may report absence.
func (r savedPut) check(t *testing.T, d driver, write bool) bool {
	t.Helper()
	method, path, body := "GET", putPath+"/operations/"+r.op, []byte(nil)
	if write {
		method, path, body = "POST", putPath, r.body
	}
	raw, status, err := d.request(t.Context(), method, path, body)
	must(t, err)
	var reply struct {
		Operation string `json:"operation_id"`
		Status    string
		Error     struct{ Code string }
		Result    struct {
			Record         string `json:"record_id"`
			Revision, Text string
		}
	}
	must(t, json.Unmarshal(raw, &reply))
	if reply.Operation != r.op {
		t.Fatal("operation mismatch", method, status, r.id)
	}
	if !write && status == http.StatusNotFound && reply.Error.Code == "NOT_FOUND" {
		return false
	}
	if status != http.StatusOK || reply.Status != "succeeded" || reply.Result.Record != r.id ||
		reply.Result.Revision != "1" || reply.Result.Text != r.want {
		t.Fatal("unexpected result", method, status, r.id)
	}
	return true
}

// Stage 32 HTTP bodies. Send the final byte on 31 connections, keeping one
// definitely incomplete. Observe only headers. The controller never reads a
// business reply before the crash. Count even headers buffered at the cut.
func interruptBatch(t *testing.T, d driver, batch []savedPut, after int) []bool {
	t.Helper()
	u, err := url.Parse(d.host.web)
	must(t, err)
	if len(batch) != 32 || u.Scheme != "http" || !net.ParseIP(u.Hostname()).IsLoopback() {
		t.Fatal("expected 32 loopback clients")
	}
	var conns []net.Conn
	var workers sync.WaitGroup
	defer func() {
		for _, c := range conns {
			_ = c.Close()
		}
		workers.Wait()
	}()
	for _, r := range batch {
		req, err := http.NewRequest("POST", d.host.web+endpoint+putPath, bytes.NewReader(r.body))
		must(t, err)
		req.Header.Set("Origin", d.host.web)
		req.Header.Set("Authorization", "Bearer "+d.token)
		req.Header.Set("Content-Type", "application/json")
		var wire bytes.Buffer
		must(t, req.Write(&wire))
		if !bytes.HasSuffix(wire.Bytes(), r.body) {
			t.Fatal("unexpected request encoding")
		}
		c, err := net.DialTimeout("tcp", u.Host, 5*time.Second)
		must(t, err)
		conns = append(conns, c)
		must(t, c.SetDeadline(time.Now().Add(5*time.Second)))
		_, err = c.Write(wire.Bytes()[:wire.Len()-1])
		must(t, err)
	}
	type header struct{ index, status int }
	results := make(chan header, len(batch)-1)
	for i, c := range conns[:len(conns)-1] {
		body := batch[i].body
		_, err = c.Write(body[len(body)-1:])
		must(t, err)
		workers.Go(func() {
			res, err := http.ReadResponse(bufio.NewReader(c), nil)
			if err != nil {
				results <- header{i, 0}
				return
			}
			results <- header{i, res.StatusCode}
			_ = c.Close()
			_ = res.Body.Close()
		})
	}
	confirmed := make([]bool, len(batch))
	for i := range len(conns) - 1 {
		r := <-results
		if r.status == http.StatusOK {
			confirmed[r.index] = true
		} else if i < after || r.status != 0 {
			t.Fatal("unexpected response at interruption", i, r.status)
		}
		if i+1 == after {
			cmd := d.host.cmd
			must(t, cmd.Process.Kill())
			var exit *exec.ExitError
			if !errors.As(cmd.Wait(), &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatal("expected Host termination by SIGKILL")
			}
		}
	}
	return confirmed
}

// Use an independent connection to the actual business database. Nothing is
// submitted between looking up a receipt and checking these totals.
func verifyRestartSQL(t *testing.T, svc services, site string, seed, count int) {
	t.Helper()
	const check = `SELECT (SELECT count(*) FROM example_transform_records),
	 (SELECT count(*) FROM example_transform_records WHERE last_operation_id='seed' AND revision=1),
	 (SELECT count(*) FROM fons_command_receipts),
	 (SELECT count(*) FROM example_transform_records r
	  JOIN fons_command_receipts c ON r.app_id=c.app_id AND r.last_operation_id=c.operation_id
	  WHERE r.app_id='studio' AND r.revision=1 AND c.outcome='succeeded'
	   AND c.command_id='example.transform.put' AND c.idempotency_scope='deployment:workspace'`
	const pgMatch = ` AND c.target_scope_json::jsonb->>'record_id'=r.record_id
	   AND c.result_json::jsonb->>'record_id'=r.record_id AND c.result_json::jsonb->>'revision'='1'
	   AND c.result_json::jsonb->>'text'=r.text)`
	const localMatch = ` AND json_extract(c.target_scope_json,'$.record_id')=r.record_id
	   AND json_extract(c.result_json,'$.record_id')=r.record_id AND json_extract(c.result_json,'$.revision')='1'
	   AND json_extract(c.result_json,'$.text')=r.text)`
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var row interface{ Scan(...any) error }
	dsn := svc.source
	if dsn == "" {
		dsn = svc.primary
	}
	if dsn != "" {
		db, err := pgx.Connect(ctx, dsn)
		must(t, err)
		defer db.Close(context.Background())
		row = db.QueryRow(ctx, check+pgMatch)
	} else {
		u := sqlite.FileURL(workspace.Location(site))
		u.RawQuery = "mode=ro"
		db, err := sql.Open("sqlite", u.String())
		must(t, err)
		defer db.Close()
		row = db.QueryRowContext(ctx, check+localMatch)
	}
	var records, seeds, receipts, matches int
	must(t, row.Scan(&records, &seeds, &receipts, &matches))
	if seeds != seed || records != seeds+count || receipts != count || matches != count {
		t.Fatalf("expected %d writes, got %d records, %d seeds, %d receipts and %d matches", count, records, seeds, receipts, matches)
	}
}

func reopenWeb(t *testing.T, d driver, before object, data bool) driver {
	t.Helper()
	d.client.CloseIdleConnections()
	p := start(t, d.host.bin, d.host.site)
	status := p.call(t, "status", object{})
	if status["storage_identity"] != before["storage_identity"] || status["host_epoch"] == before["host_epoch"] || status["primary_ready"] != true {
		t.Fatal("invalid restart identity or readiness")
	}
	current := newDriver(t, p)
	if current.revision != d.revision || len(current.window) < 32 || len(d.window) < 32 || current.window[:32] != d.window[:32] {
		t.Fatal("binding or window changed")
	}
	stale := current
	stale.token = d.token
	_, code, err := stale.request(t.Context(), "GET", "ui/manifest", nil)
	must(t, err)
	if code != http.StatusUnauthorized {
		t.Fatal("old session", code)
	}
	if data {
		// Only the dead test process could have written the private fact.
		f := p.call(t, "facts.inspect", object{})
		writer, _ := f["previous_writer"].(string)
		if f["attached"] != false || writer == "" {
			t.Fatal("missing maintenance barrier")
		}
		if v := p.call(t, "facts.review", object{"previous_writer": writer, "operation_id": "canary"}); v["revision"] != "1" {
			t.Fatal("unconfirmed fact")
		}
		p.call(t, "facts.open", object{"storage_identity": f["storage_identity"], "previous_writer": writer, "writers_stopped": true, "reconciled": true})
	}
	return current
}

func verifyRestartDelivery(t *testing.T, p *workspaceProcess, svc services, expected int) object {
	t.Helper()
	id := "primary"
	if svc.source != "" {
		id = "records"
	}
	want := fmt.Sprint(expected)
	end := time.Now().Add(30 * time.Second)
	for {
		ev := p.call(t, "event.status", object{"source_id": id})
		run := p.call(t, "execution.status", object{})
		if ev["acknowledged_sequence"] == want && ev["last_sequence"] == want &&
			run["active_tasks"] == "0" && run["task_effects"] == "1" {
			if run["worker_errors"] != "0" || run["event_effects"] != want {
				t.Fatal("unexpected delivery effects")
			}
			fact := p.call(t, "facts.receipt", object{"operation_id": "canary"})
			if fact["revision"] != "1" {
				t.Fatal("lost fact")
			}
			return object{"acknowledged": ev["acknowledged_sequence"], "events": run["event_effects"],
				"tasks": run["task_effects"], "fact_revision": fact["revision"]}
		}
		if time.Now().After(end) {
			t.Fatal("delivery did not recover")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Exercise the same two real plugins and executables as native F2. Each
// restart must resolve all earlier writes before accepting an exact retry.
func TestNativeHTTPRestart(t *testing.T) {
	out := fixture(t, "REPORT")
	var cfg struct {
		Smoke limits `json:"smoke"`
	}
	read(t, "budget.json", &cfg)
	l := cfg.Smoke
	for _, profile := range []string{"web", "sqlite", "postgres"} {
		t.Run(profile, func(t *testing.T) {
			store, bin, data := "sqlite", "WEB_BIN", profile != "web"
			if data {
				store, bin = profile, "FULL_BIN"
			}
			site := t.TempDir()
			svc := setup(t, store, profile == "sqlite", data)
			p := prepare(t, site, fixture(t, bin), store, svc, true, l)
			d := newDriver(t, p)
			known := []savedPut{remember(t, d, 0)}
			known[0].check(t, d, true)
			var rounds []object
			for _, cut := range []int{1, 8, 16} {
				before := d.host.call(t, "status", object{})
				first := len(known)
				for j := range 32 {
					known = append(known, remember(t, d, first+j))
				}
				headers := interruptBatch(t, d, known[first:], cut)
				d = reopenWeb(t, d, before, data)
				missing := []savedPut{}
				seen := 0
				for i, r := range known {
					committed := r.check(t, d, false)
					if i >= first && headers[i-first] {
						seen++
					}
					if i == len(known)-1 && committed {
						t.Fatal("partial request committed")
					}
					if !committed {
						if i < first || headers[i-first] {
							t.Fatal("confirmed write missing", r.id)
						}
						missing = append(missing, r)
					}
				}
				verifyRestartSQL(t, svc, site, l.Initial, len(known)-len(missing))
				for _, r := range missing {
					r.check(t, d, true)
				}
				for _, r := range known {
					if !r.check(t, d, false) {
						t.Fatal("missing receipt after retry", r.id)
					}
					v := d.host.call(t, "record.get", object{"record_id": r.id})
					if v["text"] != r.want || v["revision"] != "1" {
						t.Fatal("wrong value after retry", r.id)
					}
				}
				round := object{"cut": cut, "success_headers": seen, "prior": first, "committed": 32 - len(missing),
					"retried": len(missing), "final": len(known)}
				if data {
					round["effects"] = verifyRestartDelivery(t, d.host, svc, len(known))
				}
				verifyRestartSQL(t, svc, site, l.Initial, len(known))
				t.Logf("cut=%d seen=%d present=%d retry=%d final=%d", cut, seen, 32-len(missing), len(missing), len(known))
				rounds = append(rounds, round)
			}
			d.client.CloseIdleConnections()
			d.host.stop(t, l.Shutdown)
			verifyRestartSQL(t, svc, site, l.Initial, len(known))
			save(t, filepath.Join(out, "interrupted-"+profile+".json"), object{"profile": profile, "rounds": rounds,
				"data": data, "records": l.Initial + len(known), "shutdown_ms": d.host.shutdown})
		})
	}
}
