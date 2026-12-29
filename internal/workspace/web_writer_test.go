//go:build fons_web && !fons_data

package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
)

func TestWebWriterReplay(t *testing.T) {
	ctx, root := t.Context(), t.TempDir()
	cfg, err := Init(ctx, root, Config{App: "commands", Driver: "sqlite"})
	if err != nil {
		t.Fatal(err)
	}
	startHost := func() *Host {
		t.Helper()
		h, e := open(ctx, root, cfg, false, "")
		if e != nil {
			t.Fatal(e)
		}
		return h
	}
	h := startHost()
	defer func() { h.close() }()
	editor := actor{name: "test", edit: true}
	w, err := h.window(ctx, editor)
	if err != nil {
		t.Fatal(err)
	}
	operation := func() string { return fmt.Sprint(w.WindowEpoch, ".", w.NowMS, ".", core.Identity()) }
	op := operation()
	input := json.RawMessage(`{"record_id":"one","expected_revision":"0","text":"first"}`)
	const callers = 16
	var results [callers]core.Result
	var errs [callers]error
	launch := make(chan struct{})
	var workers sync.WaitGroup
	for i := range callers {
		workers.Go(func() {
			<-launch
			results[i], errs[i] = h.invoke(ctx, editor, op, input)
		})
	}
	close(launch)
	workers.Wait()
	for i, r := range results {
		if errs[i] != nil || r.OperationID != op || r.Outcome != "succeeded" || string(r.Value) != string(results[0].Value) {
			t.Fatalf("replay %d: %v", i, errs[i])
		}
	}
	next := json.RawMessage(`{"record_id":"one","expected_revision":"1","text":"second"}`)
	if _, e := h.invoke(ctx, actor{name: "test"}, op, input); e == nil || fault.Public(e).Code != "FORBIDDEN" {
		t.Fatal("unauthorized replay", e)
	}
	if _, e := h.invoke(ctx, editor, op, next); e == nil || fault.Public(e).Code != "CONFLICT" {
		t.Fatal("changed digest", e)
	}
	if _, e := h.invoke(ctx, editor, operation(), next); e != nil {
		t.Fatal(e)
	}
	if _, e := h.invoke(ctx, editor, operation(), next); e == nil || fault.Public(e).Code != "CONFLICT" {
		t.Fatal("stale revision", e)
	}
	h.close()
	h = startHost()
	replay, e := h.result(ctx, editor, op)
	if e != nil || string(replay.Value) != string(results[0].Value) {
		t.Fatal("lost original receipt", e)
	}
	body, e := h.read(ctx, editor, json.RawMessage(`{"record_id":"one"}`))
	var got map[string]string
	if e != nil || json.Unmarshal(body, &got) != nil || got["text"] != "SECOND" || got["revision"] != "2" {
		t.Fatalf("unexpected record %s: %v", body, e)
	}
	competeReplacements(t, h)
}

// Stop without running cleanup, leaving SQLite to recover the live WAL.
// The child uses the same domain, command, control repository and writer
// as a Web invocation. Only the trusted test observer can choose the cut.
func TestWebWriterCrash(t *testing.T) {
	ctx := t.Context()
	editor := actor{name: "test", edit: true}
	next := json.RawMessage(`{"record_id":"one","expected_revision":"1","text":"second"}`)
	peerInput := json.RawMessage(`{"record_id":"two","expected_revision":"0","text":"peer"}`)
	if cut := os.Getenv("FONS_TEST_WEB_CUT"); cut != "" {
		root := os.Getenv("FONS_TEST_WEB_ROOT")
		var cfg Config
		data, err := os.ReadFile(filepath.Join(root, "workspace.json"))
		if err != nil || json.Unmarshal(data, &cfg) != nil {
			t.Fatal("missing test config")
		}
		h, err := open(ctx, root, cfg, false, "")
		if err != nil {
			t.Fatal(err)
		}
		defer h.close()
		w, err := h.window(ctx, editor)
		if err != nil {
			t.Fatal(err)
		}
		key := func() string { return fmt.Sprint(w.WindowEpoch, ".", w.NowMS, ".", core.Identity()) }
		_, err = h.invoke(ctx, editor, key(), json.RawMessage(`{"record_id":"one","expected_revision":"0","text":"first"}`))
		if err != nil {
			t.Fatal(err)
		}
		op := key()
		d := h.primary
		repo := businessControl{sqlite.NewControl(d.Borrow()), 1, d.Ownership().StorageIdentity}
		e, err := d.Engine(repo, &headless.Replacement{}, core.Options{
			IdempotencyScope: scope, Queries: headless.Queries(), Repositories: headless.Repositories(),
			Policy: headless.DeploymentPolicy,
			Checkpoint: func(_ context.Context, p string) error {
				if p == strings.TrimPrefix(cut, "group-") {
					os.Exit(87)
				}
				return nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		e.SetReady(true)
		if !strings.HasPrefix(cut, "group-") {
			fmt.Println(op, d.Ownership().HostEpoch)
			_, err = e.Invoke(sqlite.RecordCommand(ctx), op, next)
			t.Fatal("missed checkpoint", err)
		}
		// Hold the current turn until both real invocations have reached
		// Write. The first member seals its owner scope before the cut.
		s := h.raw.(*sqlite.WebStore)
		peer := key()
		fmt.Println(op, d.Ownership().HostEpoch, peer)
		exited := make(chan error, 2)
		err = s.Write(sqlite.RecordCommand(ctx), d.Ownership().HostEpoch, func(c context.Context, _ storage.Tx) error {
			for i := range 2 {
				go func() {
					var failure error
					if i == 0 {
						_, failure = h.invoke(ctx, editor, peer, peerInput)
					} else {
						_, failure = e.Invoke(sqlite.RecordCommand(ctx), op, next)
					}
					exited <- failure
				}()
				for s.PendingRecords() != i+1 {
					select {
					case failure := <-exited:
						return fmt.Errorf("writer left queue: %v", failure)
					case <-c.Done():
						return c.Err()
					default:
						runtime.Gosched()
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		// Either response can win the post-commit race with process exit.
		for range 2 {
			if err := <-exited; err != nil {
				t.Fatal(err)
			}
		}
		t.Fatal("missed group checkpoint")
	}
	for _, cut := range []string{"before-commit", "after-commit", "group-before-commit", "group-after-commit"} {
		t.Run(cut, func(t *testing.T) {
			root := t.TempDir()
			cfg, err := Init(ctx, root, Config{App: "wal", Driver: "sqlite"})
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestWebWriterCrash$", "-test.timeout=30s")
			cmd.Env = append(os.Environ(), "FONS_TEST_WEB_CUT="+cut, "FONS_TEST_WEB_ROOT="+root)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			fields := strings.Fields(string(out))
			want := 2
			if strings.HasPrefix(cut, "group-") {
				want++
			}
			if !errors.As(err, &exit) || exit.ExitCode() != 87 || len(fields) != want {
				t.Fatalf("missed %s: %v %s", cut, err, out)
			}
			op, epoch := fields[0], fields[1]
			if info, err := os.Stat(Location(root) + "-wal"); err != nil || info.Size() <= 32 {
				t.Fatal("no live WAL", err)
			}
			h, err := open(ctx, root, cfg, false, "")
			if err != nil {
				t.Fatal(err)
			}
			defer h.close()
			if h.primary.Ownership().HostEpoch == epoch {
				t.Fatal("reused epoch")
			}
			verify := func(id, text, revision string) {
				t.Helper()
				body, err := h.read(ctx, editor, json.RawMessage(fmt.Sprintf(`{"record_id":%q}`, id)))
				var got map[string]string
				if err != nil || json.Unmarshal(body, &got) != nil || got["text"] != text || got["revision"] != revision {
					t.Fatalf("recovered record %s: %v", body, err)
				}
			}
			saved, err := h.result(ctx, editor, op)
			if strings.HasSuffix(cut, "before-commit") {
				if err == nil || fault.Public(err).Reason != "receipt.missing" {
					t.Fatal("unexpected receipt", err)
				}
				verify("one", "FIRST", "1")
			} else {
				if err != nil || saved.OperationID != op || saved.Outcome != "succeeded" {
					t.Fatal("missing receipt", err)
				}
				verify("one", "SECOND", "2")
			}
			if want == 3 {
				peer := fields[2]
				known, err := h.result(ctx, editor, peer)
				if cut == "group-before-commit" {
					if err == nil || fault.Public(err).Reason != "receipt.missing" {
						t.Fatal("orphan peer receipt", err)
					}
					verify("two", "", "0")
				} else {
					if err != nil || known.OperationID != peer || known.Outcome != "succeeded" {
						t.Fatal("lost peer receipt", err)
					}
					verify("two", "PEER", "1")
				}
				for range 2 {
					result, err := h.invoke(ctx, editor, peer, peerInput)
					if err != nil || result.OperationID != peer || result.Outcome != "succeeded" || known.Value != nil && string(known.Value) != string(result.Value) {
						t.Fatal("peer replay", err)
					}
					known = result
				}
				verify("two", "PEER", "1")
			}
			for range 2 {
				replay, err := h.invoke(ctx, editor, op, next)
				if err != nil || replay.OperationID != op || replay.Outcome != "succeeded" ||
					saved.Value != nil && string(replay.Value) != string(saved.Value) {
					t.Fatal("replay", err)
				}
				saved = replay
			}
			verify("one", "SECOND", "2")
			receipt, err := h.result(ctx, editor, op)
			if err != nil || receipt.OperationID != op || string(receipt.Value) != string(saved.Value) {
				t.Fatal("changed receipt", err)
			}
		})
	}
}
