//go:build fons_data && fons_web && linux

package f2_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"fons.dev/fons/internal/controlwire"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/workspace"
)

type limits struct {
	Initial     int     `json:"initial_records"`
	Size        int     `json:"input_bytes"`
	Rejected    []int   `json:"rejected_bytes"`
	Concurrency []int   `json:"concurrency"`
	Warm        int     `json:"warmup_requests"`
	Count       int     `json:"measured_requests"`
	Repeat      int     `json:"repetitions"`
	Seconds     int     `json:"max_run_seconds"`
	P95         float64 `json:"p95_ms"`
	P99         float64 `json:"p99_ms"`
	RSS         int64   `json:"peak_host_rss_mib"`
	Growth      int64   `json:"disk_growth_mib"`
	Shutdown    int64   `json:"shutdown_ms"`
	Workers     int     `json:"remaining_workers"`
}
type workspaceProcess struct {
	cmd            *exec.Cmd
	site, web, bin string
	shutdown       int64
}

func start(t *testing.T, bin, site string) *workspaceProcess {
	t.Helper()
	p := &workspaceProcess{site: site, bin: bin}
	p.cmd = exec.Command(bin, "serve", "-root", site)
	out, e := p.cmd.StdoutPipe()
	must(t, e)
	p.cmd.Stderr = os.Stderr
	must(t, p.cmd.Start())
	t.Cleanup(func() {
		if p.cmd.ProcessState == nil {
			_ = p.cmd.Process.Kill()
			_ = p.cmd.Wait()
		}
	})
	type announcement struct {
		Web   string `json:"web"`
		Ready bool   `json:"primary_ready"`
	}
	var meta announcement
	ready := make(chan error, 1)
	go func() { ready <- json.NewDecoder(out).Decode(&meta) }()
	select {
	case e := <-ready:
		must(t, e)
	case <-time.After(15 * time.Second):
		t.Fatal("startup timed out")
	}
	if !meta.Ready {
		t.Fatal("not ready")
	}
	p.web = meta.Web
	return p
}
func (p *workspaceProcess) rpc(c context.Context, method string, v any) (json.RawMessage, error) {
	conn, e := local.Dial(c, workspace.Location(p.site))
	if e != nil {
		return nil, e
	}
	reply, e := controlwire.Call(c, conn, method, v)
	if e != nil {
		return nil, e
	}
	if !reply.OK {
		return nil, reply.Error
	}
	return reply.Result, nil
}
func (p *workspaceProcess) call(t *testing.T, method string, v any) object {
	t.Helper()
	raw, e := p.rpc(t.Context(), method, v)
	if e != nil {
		t.Fatalf("%s %v (%s)", method, e, fault.Public(e).Reason)
	}
	var result object
	must(t, json.Unmarshal(raw, &result))
	return result
}
func (p *workspaceProcess) stop(t *testing.T, limit int64) {
	t.Helper()
	began := time.Now()
	p.call(t, "stop", object{})
	finished := make(chan error, 1)
	go func() { finished <- p.cmd.Wait() }()
	select {
	case e := <-finished:
		must(t, e)
	case <-time.After(time.Duration(limit) * time.Millisecond):
		_ = p.cmd.Process.Kill()
		<-finished
		t.Fatal("shutdown timed out")
	}
	p.shutdown = time.Since(began).Milliseconds()
	if p.shutdown > limit || !p.cmd.ProcessState.Exited() {
		t.Fatal("incomplete shutdown", p.shutdown)
	}
}

// Prime the benchmark only while the Host is stopped. Baseline rows model
// pre-existing data. They are not counted as writes or delivery attempts.
func seed(t *testing.T, svc services, site string, n int) {
	t.Helper()
	dsn := svc.source
	if dsn == "" {
		dsn = svc.primary
	}
	if dsn != "" {
		ctx := t.Context()
		c, e := pgx.Connect(ctx, dsn)
		must(t, e)
		defer c.Close(context.Background())
		tag, e := c.Exec(ctx, `INSERT INTO example_transform_records(app_id,record_id,text,revision,last_operation_id)
      SELECT 'studio','baseline-'||i,repeat('B',1024),1,'seed' FROM generate_series(1,$1::integer) AS i`, n)
		must(t, e)
		if tag.RowsAffected() != int64(n) {
			t.Fatal("baseline")
		}
		return
	}
	db, e := sql.Open("sqlite", workspace.Location(site))
	must(t, e)
	defer db.Close()
	r, e := db.ExecContext(t.Context(), `WITH RECURSIVE series(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM series WHERE i<?)
   INSERT INTO example_transform_records(app_id,record_id,text,revision,last_operation_id)
    SELECT 'studio','baseline-'||i,?,1,'seed' FROM series`, n, strings.Repeat("B", 1024))
	must(t, e)
	if total, e := r.RowsAffected(); e != nil || total != int64(n) {
		t.Fatal(total, e)
	}
}
func bytesUsed(t *testing.T, svc services, site string) int64 {
	t.Helper()
	var total int64
	addDir := func(path string) {
		must(t, filepath.Walk(path, func(_ string, info os.FileInfo, err error) error {
			if err == nil && info.Mode().IsRegular() {
				total += info.Size()
			}
			return err
		}))
	}
	addDir(site)
	if svc.cache != nil {
		addDir(svc.cache.Dir)
		addDir(svc.facts.Dir)
	}
	for _, dsn := range []string{svc.source, svc.primary} {
		if dsn == "" {
			continue
		}
		c, e := pgx.Connect(t.Context(), dsn)
		must(t, e)
		var n int64
		must(t, c.QueryRow(t.Context(), `SELECT pg_database_size(current_database())`).Scan(&n))
		must(t, c.Close(t.Context()))
		total += n
	}
	return total
}
func peak(t *testing.T, pid int) int64 {
	f, e := os.Open(fmt.Sprintf("/proc/%d/status", pid))
	must(t, e)
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		if strings.HasPrefix(scanner.Text(), "VmHWM:") {
			kb, e := strconv.ParseInt(strings.Fields(scanner.Text())[1], 10, 64)
			must(t, e)
			return kb * 1024
		}
	}
	t.Fatal("no measured peak")
	return 0
}

type pin struct {
	Release string `json:"release"`
	Path    string `json:"path"`
}

func install(t *testing.T, p *workspaceProcess) {
	t.Helper()
	for _, name := range []string{"editor", "inspector"} {
		var v pin
		read(t, filepath.Join("../../examples/web", name, "dist/pin.json"), &v)
		for _, action := range []string{"install", "activate"} {
			args := object{"operation_id": "test." + action + "." + name, "action": action, "plugin_id": "fons-example." + name, "release": v.Release, "expected_revision": "0"}
			if action == "install" {
				args["path"] = v.Path
			}
			p.call(t, "web.change", args)
		}
	}
}

func prepare(t *testing.T, site, bin, driver string, svc services, web bool, l limits) *workspaceProcess {
	t.Helper()
	data := svc.cache != nil
	cfg := workspace.Config{App: "studio", Driver: driver, Sources: svc.source != "", Events: data, Tasks: data, Facts: data, Cache: data}
	if web {
		var runtime pin
		read(t, "../../web/dist/pin.json", &runtime)
		cfg.RuntimeDir, cfg.RuntimePin = runtime.Path, runtime.Release
	}
	encoded, e := json.Marshal(cfg)
	must(t, e)
	init := exec.CommandContext(t.Context(), bin, "init", "-root", site)
	init.Stdin = bytes.NewReader(encoded)
	if log, e := init.CombinedOutput(); e != nil {
		t.Fatalf("init %v: %.512s", e, log)
	}
	p := start(t, bin, site)
	if data && svc.source != "" {
		p.call(t, "source.register", object{"operation_id": "register.source", "source_id": "records", "connection_ref": "FONS_SOURCE_RECORDS"})
		p.call(t, "source.rebind", object{"operation_id": "bind.records", "owner_id": "example.transform", "binding_id": "records", "source_id": "records", "expected_revision": "1"})
	}
	if web {
		install(t, p)
	}
	p.stop(t, l.Shutdown)
	seed(t, svc, site, l.Initial)
	p = start(t, bin, site)
	if (p.web != "") != web {
		t.Fatal("unexpected Web profile")
	}
	if data {
		status := p.call(t, "facts.inspect", object{})
		p.call(t, "facts.open", object{"storage_identity": status["storage_identity"], "previous_writer": "", "writers_stopped": true, "reconciled": true})
		p.call(t, "facts.put", object{"operation_id": "canary", "key": "test", "expected_revision": "0", "value": object{"status": "enabled"}})
		p.call(t, "task.grant", object{"expected_revision": "1", "expires_at_ms": fmt.Sprint(time.Now().Add(time.Hour).UnixMilli())})
		p.call(t, "task.submit", object{"idempotency_key": "workload"})
	}
	if got := p.call(t, "record.get", object{"record_id": fmt.Sprintf("baseline-%d", l.Initial)}); got["revision"] != "1" {
		t.Fatal("seed not visible")
	}
	return p
}

type driver struct {
	host                    *workspaceProcess
	client                  *http.Client
	token, revision, window string
}

const endpoint = "/api/fons/v1/"

func (d driver) request(ctx context.Context, method, path string, body []byte) ([]byte, int, error) {
	r, e := http.NewRequestWithContext(ctx, method, d.host.web+endpoint+path, bytes.NewReader(body))
	if e != nil {
		return nil, 0, e
	}
	r.Header.Set("Origin", d.host.web)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+d.token)
	res, e := d.client.Do(r)
	if e != nil {
		return nil, 0, e
	}
	defer res.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(res.Body, 262145))
	return raw, res.StatusCode, e
}
func newDriver(t *testing.T, p *workspaceProcess) driver {
	t.Helper()
	d := driver{host: p}
	w := p.call(t, "record.window", object{})
	d.window = fmt.Sprint(w["window_epoch"], ".", w["now_ms"], ".")
	if p.web != "" {
		d.client = &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 32}, Timeout: 5 * time.Second}
		t.Cleanup(d.client.CloseIdleConnections)
		d.token = p.call(t, "web.issue", object{"subject": "runner", "role": "editor"})["token"].(string)
		raw, status, e := d.request(t.Context(), "GET", "ui/manifest", nil)
		must(t, e)
		if status != 200 {
			t.Fatal("manifest", status)
		}
		var view struct {
			Plugins []struct {
				Contributions []struct {
					ID  string `json:"binding_id"`
					Rev string `json:"binding_revision"`
				} `json:"contributions"`
			} `json:"plugins"`
		}
		must(t, json.Unmarshal(raw, &view))
		for _, plugin := range view.Plugins {
			for _, item := range plugin.Contributions {
				if item.ID == "workspace.editor" {
					d.revision = item.Rev
				}
			}
		}
		if d.revision == "" {
			t.Fatal("editor not present")
		}
	}
	return d
}

func (d driver) invoke(c context.Context, id, text, expected string) error {
	op := d.window + core.Identity()
	input := object{"record_id": id, "expected_revision": "0", "text": text}
	request := object{"operation_id": op, "input": input}
	var reply struct {
		Operation string          `json:"operation_id"`
		State     string          `json:"status"`
		Outcome   string          `json:"outcome"`
		Result    json.RawMessage `json:"result"`
		Value     json.RawMessage `json:"value"`
	}
	var raw []byte
	var e error
	if d.client == nil {
		raw, e = d.host.rpc(c, "record.put", request)
	} else {
		request["expected_bindings"] = map[string]string{"workspace.editor": d.revision}
		request["contract_version"] = "1.0.0"
		body, _ := json.Marshal(request)
		var status int
		raw, status, e = d.request(c, "POST", "commands/example.transform.put", body)
		if e == nil && status != 200 {
			return fmt.Errorf("HTTP %d: %.300s", status, raw)
		}
	}
	if e != nil {
		return e
	}
	if e = json.Unmarshal(raw, &reply); e != nil {
		return e
	}
	if reply.Operation != op {
		return errors.New("changed operation ID")
	}
	if d.client != nil {
		if reply.State != "succeeded" {
			return errors.New("missing success")
		}
		reply.Value = reply.Result
	} else if reply.Outcome != "succeeded" {
		return errors.New("missing local success")
	}
	var result struct {
		Record   string `json:"record_id"`
		Revision string `json:"revision"`
		Text     string `json:"text"`
	}
	if e = json.Unmarshal(reply.Value, &result); e != nil {
		return e
	}
	if result.Revision != "1" || result.Record != id || result.Text != expected {
		return errors.New("incorrect committed result")
	}
	return nil
}
func (d driver) oversized(t *testing.T, l limits) {
	t.Helper()
	for i, n := range l.Rejected {
		id := fmt.Sprint("reject-", i)
		if d.client == nil {
			err := d.invoke(t.Context(), id, strings.Repeat("b", n), "")
			if err == nil {
				t.Fatal("oversize command committed")
			}
			if n < controlwire.MaxFrame && fault.Public(err).Code != "INVALID_ARGUMENT" {
				t.Fatal("expected input rejection", err)
			}
		} else {
			v := object{"operation_id": d.window + core.Identity(), "contract_version": "1.0.0", "expected_bindings": object{"workspace.editor": d.revision}, "input": object{"record_id": id, "expected_revision": "0", "text": strings.Repeat("b", n)}}
			body, _ := json.Marshal(v)
			_, status, e := d.request(t.Context(), "POST", "commands/example.transform.put", body)
			if status != 429 || e != nil {
				t.Fatal("expected bounded HTTP rejection", status, e)
			}
		}
		if got := d.host.call(t, "record.get", object{"record_id": id}); got["revision"] != "0" {
			t.Fatal("oversize write")
		}
	}
}
func (d driver) load(t *testing.T, l limits, base string, concurrency, n int) object {
	t.Helper()
	text, expected := strings.Repeat("a", l.Size), strings.Repeat("A", l.Size)
	latencies := make([]float64, n)
	failures := make([]error, n)
	queue := make(chan int)
	var workers sync.WaitGroup
	ctx, cancel := context.WithTimeout(t.Context(), time.Duration(l.Seconds)*time.Second)
	defer cancel()
	for range concurrency {
		workers.Go(func() {
			for i := range queue {
				start := time.Now()
				call, done := context.WithTimeout(ctx, 5*time.Second)
				failures[i] = d.invoke(call, fmt.Sprintf("%s-%d", base, i), text, expected)
				done()
				latencies[i] = float64(time.Since(start)) / float64(time.Millisecond)
			}
		})
	}
	began := time.Now()
	for i := range n {
		queue <- i
	}
	close(queue)
	workers.Wait()
	elapsed := time.Since(began).Seconds()
	sort.Float64s(latencies)
	quantile := func(q float64) float64 { return latencies[int(math.Ceil(q*float64(n)))-1] }
	p95, p99 := quantile(.95), quantile(.99)
	errorsByReason := map[string]int{}
	for _, e := range failures {
		if e != nil {
			errorsByReason[e.Error()]++
		}
	}
	t.Logf("%s n=%d c=%d p95=%.2fms p99=%.2fms t=%.2fs errors=%v", base, n, concurrency, p95, p99, elapsed, errorsByReason)
	if len(errorsByReason) != 0 || elapsed > float64(l.Seconds) || p95 > l.P95 || p99 > l.P99 {
		t.Fatal("smoke budget exceeded")
	}
	return object{"concurrency": concurrency, "count": n, "elapsed_s": elapsed, "p50_ms": quantile(.5), "p95_ms": p95, "p99_ms": p99, "max_ms": latencies[n-1], "ops_per_second": float64(n) / elapsed, "errors": 0}
}

func TestNativeSmoke(t *testing.T) {
	out := fixture(t, "REPORT")
	var config struct {
		Smoke limits `json:"smoke"`
	}
	read(t, "budget.json", &config)
	raw, e := os.ReadFile("budget.json")
	must(t, e)
	l := config.Smoke
	if runtime.GOMAXPROCS(0) != 4 || runtime.GOARCH != "amd64" || runtime.Version() != "go1.26.0" || l.Initial != 10000 || l.Count <= 0 || l.Size != 1024 || l.Repeat < 3 || len(l.Concurrency) != 3 {
		t.Fatal("incorrect native budget or machine")
	}
	for _, profile := range []struct {
		name, driver, bin string
		web, data         bool
	}{
		{"web", "sqlite", "WEB_BIN", true, false},
		{"sqlite-local", "sqlite", "DATA_BIN", false, true},
		{"postgres-local", "postgres", "DATA_BIN", false, true},
		{"sqlite-web", "sqlite", "FULL_BIN", true, true},
		{"postgres-web", "postgres", "FULL_BIN", true, true},
	} {
		t.Run(profile.name, func(t *testing.T) {
			site := t.TempDir()
			svc := setup(t, profile.driver, profile.data && profile.driver == "sqlite", profile.data)
			p := prepare(t, site, fixture(t, profile.bin), profile.driver, svc, profile.web, l)
			before := bytesUsed(t, svc, site)
			d := newDriver(t, p)
			d.oversized(t, l)
			entries := []object{}
			expected := 0
			for _, n := range l.Concurrency {
				for run := range l.Repeat {
					name := fmt.Sprintf("c%d-r%d", n, run+1)
					d.load(t, l, name+"-warm", n, l.Warm)
					result := d.load(t, l, name, n, l.Count)
					result["repetition"] = run + 1
					entries = append(entries, result)
					expected += l.Warm + l.Count
				}
			}
			var status object
			if profile.data {
				id := "primary"
				if svc.source != "" {
					id = "records"
				}
				deadline := time.Now().Add(time.Duration(l.Seconds) * time.Second)
				for {
					status = p.call(t, "event.status", object{"source_id": id})
					if status["acknowledged_sequence"] == fmt.Sprint(expected) && status["last_sequence"] == fmt.Sprint(expected) {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("ordered delivery backlog", status)
					}
					time.Sleep(100 * time.Millisecond)
				}
				status = p.call(t, "execution.status", object{})
				if status["task_effects"] != "1" || status["event_effects"] != fmt.Sprint(expected) || status["worker_errors"] != "0" || status["active_tasks"] != "0" {
					t.Fatal(status)
				}
				if v := p.call(t, "facts.receipt", object{"operation_id": "canary"}); v["revision"] != "1" {
					t.Fatal("fact missing")
				}
			}
			if d.client != nil {
				d.client.CloseIdleConnections()
			}
			rss := peak(t, p.cmd.Process.Pid)
			after := bytesUsed(t, svc, site)
			p.stop(t, l.Shutdown)
			if rss > l.RSS<<20 || after-before > l.Growth<<20 || l.Workers != 0 {
				t.Fatalf("resource budget peak %d growth %d", rss, after-before)
			}
			result := object{"passed": true, "profile": profile.name, "budget_sha256": fmt.Sprintf("%x", sha256.Sum256(raw)),
				"initial_records": l.Initial, "measured": entries, "peak_host_rss_bytes": rss, "growth_bytes": after - before,
				"shutdown_ms": p.shutdown, "remaining_workers": 0, "host_user_ms": p.cmd.ProcessState.UserTime().Milliseconds(),
				"host_system_ms": p.cmd.ProcessState.SystemTime().Milliseconds(), "committed": expected, "execution": status}
			save(t, filepath.Join(out, "smoke-"+profile.name+".json"), result)
		})
	}
}
