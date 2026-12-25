//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package f3_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fons.dev/fons/internal/controlwire"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/workspace"
)

type obj = map[string]any

func fixture(t *testing.T, name string) string {
	t.Helper()
	if os.Getenv("FONS_F3_REPORT") == "" {
		t.Skip("use scripts/verify-f3.py to supply native fixtures")
	}
	path := os.Getenv("FONS_F3_" + name)
	if !filepath.IsAbs(path) {
		t.Fatal("missing F3 fixture", name)
	}
	return path
}
func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func read(t *testing.T, path string) []byte {
	t.Helper()
	b, e := os.ReadFile(path)
	must(t, e)
	return b
}
func body(t *testing.T, v any) []byte {
	t.Helper()
	b, e := json.Marshal(v)
	must(t, e)
	return b
}
func object(t *testing.T, b []byte) obj {
	t.Helper()
	var result obj
	must(t, json.Unmarshal(b, &result))
	return result
}
func report(t *testing.T, name string, v any) {
	t.Helper()
	b, e := json.MarshalIndent(v, "", "  ")
	must(t, e)
	must(t, os.WriteFile(filepath.Join(fixture(t, "REPORT"), name+".json"), append(b, '\n'), 0600))
}
func pin(t *testing.T, project string) obj {
	return object(t, read(t, filepath.Join("../..", project, "dist", "pin.json")))
}
func run(t *testing.T, bin, key string, ok bool, input obj, args ...string) obj {
	t.Helper()
	c, cancel := context.WithTimeout(t.Context(), 130*time.Second)
	defer cancel()
	p := exec.CommandContext(c, bin, args...)
	if key != "" {
		p.Env = append(os.Environ(), "FONS_RECOVERY_KEY="+key)
	}
	if input != nil {
		p.Stdin = bytes.NewReader(body(t, input))
	}
	var stderr bytes.Buffer
	p.Stderr = &stderr
	output, e := p.Output()
	if ok && stderr.Len() != 0 || !ok && len(output) != 0 {
		t.Fatalf("unexpected output stream for %s", args[0])
	}
	if !ok {
		output = stderr.Bytes()
	}
	for _, s := range []string{key, os.Getenv("FONS_PRIMARY"), os.Getenv("FONS_SOURCE_EXTRA"), os.Getenv("FONS_FACTS"), os.Getenv("FONS_CACHE"), "postgres://", "unix://"} {
		if len(s) > 0 && bytes.Contains(output, []byte(s)) {
			t.Fatal("sensitive output from", args[0])
		}
	}
	if !json.Valid(output) {
		t.Fatalf("expected a single JSON value for %s", args[0])
	}
	v := object(t, output)
	if c.Err() != nil || (e == nil) != ok || !ok && v["code"] == nil {
		t.Fatalf("unexpected exit for %s %v (%v %v)", args[0], e, v["code"], v["reason"])
	}
	return v
}

type host struct {
	stderr          *bytes.Buffer
	cmd             *exec.Cmd
	dir, web, epoch string
	t               *testing.T
}

func serve(t *testing.T, bin, dir string) *host {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), bin, "serve", "-root", dir)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, e := cmd.StdoutPipe()
	must(t, e)
	must(t, cmd.Start())
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	var meta struct {
		Web   string `json:"web"`
		Ready bool   `json:"primary_ready"`
		Epoch string `json:"host_epoch"`
	}
	result := make(chan error, 1)
	go func() { result <- json.NewDecoder(out).Decode(&meta) }()
	select {
	case e := <-result:
		must(t, e)
	case <-time.After(15 * time.Second):
		t.Fatal("workspace startup timeout")
	}
	if !meta.Ready || len(meta.Epoch) != 32 || !strings.HasPrefix(meta.Web, "http://127.0.0.1:") {
		t.Fatal("incomplete startup")
	}
	return &host{cmd: cmd, dir: dir, web: meta.Web, epoch: meta.Epoch, t: t, stderr: &stderr}
}
func (h *host) call(method string, v obj) obj {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(h.t.Context(), 8*time.Second)
	defer cancel()
	conn, e := local.Dial(ctx, workspace.Location(h.dir))
	must(h.t, e)
	r, e := controlwire.Call(ctx, conn, method, v)
	must(h.t, e)
	if !r.OK {
		h.t.Fatal(method, r.Error)
	}
	return object(h.t, r.Result)
}

func (h *host) wait(method string, v obj, k string, want any) {
	h.t.Helper()
	stop := time.Now().Add(10 * time.Second)
	for time.Now().Before(stop) {
		if h.call(method, v)[k] == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	h.t.Fatalf("stalled %s %s", method, k)
}
func (h *host) operation() string {
	w := h.call("record.window", obj{})
	return fmt.Sprint(w["window_epoch"], ".", w["now_ms"], ".", core.Identity())
}
func (h *host) put(rev, text string) obj {
	h.t.Helper()
	input := obj{"operation_id": h.operation(), "input": obj{"record_id": "hello", "expected_revision": rev, "text": text}}
	for range 2 {
		if h.call("record.put", input)["outcome"] != "succeeded" {
			h.t.Fatal("write failed")
		}
	}
	return input
}
func (h *host) install() {
	for _, k := range []string{"editor", "inspector"} {
		p := pin(h.t, "examples/web/"+k)
		for _, a := range []string{"install", "activate"} {
			v := obj{"operation_id": a + "." + k, "action": a, "plugin_id": "fons-example." + k, "release": p["release"], "expected_revision": "0"}
			if a == "install" {
				v["path"] = p["path"]
			}
			h.call("web.change", v)
		}
	}
}
func (h *host) assets() {
	h.t.Helper()
	plugins := h.call("web.status", obj{})["plugins"].([]any)
	if len(plugins) != 2 {
		h.t.Fatal("wrong plugin count")
	}
	client := http.Client{Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	for _, entry := range plugins {
		p := entry.(obj)
		name := strings.TrimPrefix(p["plugin_id"].(string), "fons-example.")
		var expected obj
		switch name {
		case "editor", "inspector":
			expected = pin(h.t, "examples/web/"+name)
		default:
			h.t.Fatal("unknown plugin")
		}
		if p["state"] != "ready" || p["current"] != true || p["release"] != expected["release"] {
			h.t.Fatal("release mismatch")
		}
		resp, e := client.Get(h.web + "/assets/plugins/" + p["release"].(string) + "/entry.js")
		must(h.t, e)
		b, e := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		resp.Body.Close()
		must(h.t, e)
		if resp.StatusCode != 200 || !bytes.Equal(b, read(h.t, filepath.Join(expected["path"].(string), "entry.js"))) {
			h.t.Fatal("asset mismatch", resp.StatusCode)
		}
	}
}
func (h *host) stop() int64 {
	h.t.Helper()
	start := time.Now()
	h.call("stop", obj{})
	finished := make(chan error, 1)
	go func() { finished <- h.cmd.Wait() }()
	select {
	case e := <-finished:
		must(h.t, e)
	case <-time.After(5 * time.Second):
		_ = h.cmd.Process.Kill()
		<-finished
		h.t.Fatal("stop timeout")
	}
	ms := time.Since(start).Milliseconds()
	if ms > 5000 {
		h.t.Fatal("drain too slow", ms)
	}
	return ms
}
