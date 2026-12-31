//go:build fons_media && fons_recovery && fons_data && fons_web && linux && amd64

package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	rec "fons.dev/fons/internal/recovery"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

// This fixture never takes a cluster URL, data directory or PID from the
// caller. Only signal the exact child started for this test.
type recoveryCluster struct {
	bin, dir, socket string
	process          *exec.Cmd
	guest            *syscall.Credential
	done             chan error
	starts           int
}

func newRecoveryCluster(t *testing.T) *recoveryCluster {
	t.Helper()
	bin := os.Getenv("FONS_TEST_POSTGRES_BIN")
	if !filepath.IsAbs(bin) || os.Geteuid() == 0 {
		t.Fatal("set FONS_TEST_POSTGRES_BIN to the trusted PostgreSQL 17.12 bin directory and run as a non-root user")
	}
	for _, kv := range os.Environ() {
		if k, _, ok := strings.Cut(kv, "="); ok && strings.HasPrefix(k, "PG") {
			t.Setenv(k, "")
		}
	}
	p := &recoveryCluster{bin: bin, dir: filepath.Join(t.TempDir(), "data"), socket: t.TempDir()}
	t.Setenv("LC_ALL", "C")
	t.Setenv("HOME", t.TempDir())
	initdb := exec.CommandContext(t.Context(), filepath.Join(bin, "initdb"), "-D", p.dir, "-E", "UTF8", "--no-locale", "--auth-local=trust", "--auth-host=reject", "-U", "fons")
	if b, err := initdb.CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	t.Cleanup(func() {
		if p.process != nil {
			p.stop(t, syscall.SIGINT)
		}
	})
	p.start(t)
	return p
}

func (p *recoveryCluster) db(name string) string {
	return "postgres://fons@/" + name + "?port=5432&sslmode=disable&host=" + url.QueryEscape(p.socket)
}

func (p *recoveryCluster) connect(t *testing.T, name string) *pgx.Conn {
	t.Helper()
	c, err := pgx.Connect(t.Context(), p.db(name))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (p *recoveryCluster) start(t *testing.T) {
	t.Helper()
	log := filepath.Join(p.socket, fmt.Sprintf("test-%02d.log", p.starts))
	file, err := os.OpenFile(log, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	cmd := exec.Command(filepath.Join(p.bin, "postgres"), "-D", p.dir, "-h", "", "-k", p.socket, "-p", "5432", "-c", "fsync=on", "-c", "full_page_writes=on", "-c", "synchronous_commit=on")
	if p.guest != nil {
		// Run only the server under the owner of the private guest data.
		// Its log and socket stay off the disk used for fault injection.
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: p.guest}
		cmd.Env = []string{"PATH=/bin", "LD_LIBRARY_PATH=/lib64", "LC_ALL=C", "TZ=UTC"}
		cmd.Args = append(cmd.Args, "-c", "restart_after_crash=off", "-c", "jit=off",
			"-c", "shared_buffers=16MB", "-c", "max_connections=32",
			"-c", "dynamic_shared_memory_type=mmap", "-c", "autovacuum=off")
	}
	cmd.Stdout, cmd.Stderr = file, file
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	p.process, p.done = cmd, done
	go func() { done <- cmd.Wait() }()
	started := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	interval := 20 * time.Millisecond
	attempts := 0
	for {
		select {
		case e := <-done:
			p.process = nil
			t.Fatal("postgres exited", e, string(fileBytes(t, log)))
		case <-ctx.Done():
			t.Fatal("postgres readiness", ctx.Err(), "attempts", attempts)
		case <-time.After(interval):
			attempts++
			c, err := pgx.Connect(ctx, p.db("postgres"))
			if err != nil {
				// A connection can fork a backend even during crash
				// recovery. Leave the emulated CPU to the startup process.
				if p.guest != nil && interval < 320*time.Millisecond {
					interval *= 2
				}
				continue
			}
			var ok bool
			err = c.QueryRow(ctx, `SELECT current_setting('data_directory')=$1
              AND current_setting('server_version_num')='170012'
              AND current_setting('listen_addresses')='' AND inet_server_addr() IS NULL
              AND current_setting('fsync')='on' AND current_setting('full_page_writes')='on'
              AND current_setting('synchronous_commit')='on' AND NOT pg_is_in_recovery()`, p.dir).Scan(&ok)
			c.Close(ctx)
			if err != nil || !ok {
				t.Fatal("unexpected PostgreSQL location, version or settings", err)
			}
			if p.starts > 0 && !bytes.Contains(fileBytes(t, log), []byte("automatic recovery in progress")) {
				t.Fatal("missing WAL recovery")
			}
			if p.guest != nil {
				fmt.Printf("F3_PG_READY attempts=%d elapsed_ms=%d\n", attempts, time.Since(started).Milliseconds())
			}
			p.starts++
			return
		}
	}
}

func (p *recoveryCluster) stop(t *testing.T, sig syscall.Signal) {
	t.Helper()
	if err := p.process.Process.Signal(sig); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-p.done:
		p.process = nil
		if err != nil {
			t.Fatal(err)
		}
		if sig == syscall.SIGQUIT {
			// A handled immediate shutdown can exit successfully. Require the
			// server's own diagnosis both here and on the subsequent boot.
			log := filepath.Join(p.socket, fmt.Sprintf("test-%02d.log", p.starts-1))
			if !bytes.Contains(fileBytes(t, log), []byte("received immediate shutdown request")) {
				t.Fatal("missing immediate shutdown")
			}
		}
	case <-time.After(15 * time.Second):
		t.Fatal("postgres did not stop")
	}
}

func (p *recoveryCluster) fresh(t *testing.T) *testdb.Redis {
	t.Helper()
	c := p.connect(t, "postgres")
	defer c.Close(context.Background())
	for _, key := range []string{"FONS_PRIMARY", "FONS_SOURCE_EXTRA"} {
		name := "fons_" + core.Identity()
		if _, err := c.Exec(t.Context(), "CREATE DATABASE "+name); err != nil {
			t.Fatal(err)
		}
		t.Setenv(key, p.db(name))
	}
	target := testdb.StartRedis(t, "facts")
	t.Setenv("FONS_FACTS", target.URL)
	return target
}

// Inspect each database only after all maintenance connections have closed.
// Count actual business rows and their receipts, not just schema existence.
func committedPair(t *testing.T, primary, extra bool, ops [2]string) {
	t.Helper()
	checkPair(t, primary, extra, ops, false)
}

func checkPair(t *testing.T, primary, extra bool, ops [2]string, live bool) {
	t.Helper()
	for i, entry := range []struct {
		key       string
		committed bool
	}{
		{"FONS_PRIMARY", primary}, {"FONS_SOURCE_EXTRA", extra},
	} {
		c, err := pgx.Connect(t.Context(), os.Getenv(entry.key))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close(context.Background())
		var n int
		if err = c.QueryRow(t.Context(), `SELECT count(*) FROM pg_catalog.pg_class
WHERE relnamespace='public'::regnamespace AND relkind='r'`).Scan(&n); err != nil || (n > 0) != entry.committed {
			t.Fatal("unexpected recovered schema", entry.key, n, err)
		}
		if n == 0 {
			continue
		}
		var ok bool
		expected := 1
		if live && i == 1 {
			expected++
			if err = c.QueryRow(t.Context(), `SELECT EXISTS(
 SELECT 1 FROM example_transform_records r JOIN fons_command_receipts c
 ON c.operation_id=r.last_operation_id AND c.app_id=r.app_id
 WHERE r.record_id='live' AND r.text='CONFIRMED' AND r.revision=1
 AND c.operation_id<>$1 AND c.outcome='succeeded')`, ops[i]).Scan(&ok); err != nil || !ok {
				t.Fatal("lost live SQL effect or receipt", err)
			}
		}
		if err = c.QueryRow(t.Context(), `SELECT
(SELECT count(*) FROM example_transform_records)=$2 AND (SELECT count(*) FROM fons_command_receipts)=$2 AND EXISTS(
 SELECT 1 FROM example_transform_records r JOIN fons_command_receipts c
 ON c.operation_id=r.last_operation_id AND c.app_id=r.app_id
 WHERE r.revision=1 AND c.operation_id=$1 AND c.outcome='succeeded')`, ops[i], expected).Scan(&ok); err != nil || !ok {
			t.Fatal("wrong recovered effect or receipt", entry.key, err)
		}
	}
}

func TestRecoveryPostgresCrash(t *testing.T) {
	p := newRecoveryCluster(t)
	p.fresh(t)
	root := t.TempDir()
	cfg, err := Init(t.Context(), root, Config{App: "cluster", Driver: "postgres", Sources: true, Facts: true})
	if err != nil {
		t.Fatal(err)
	}
	h, stop := start(t, root, cfg)
	h.call("source.register", args{"source_id": "extra", "connection_ref": "FONS_SOURCE_EXTRA", "operation_id": "new.extra"})
	a := h.save("a", "0", "primary")
	h.bind(records.Owner, records.ID, "extra", "1")
	b := h.save("b", "0", "extra")
	ops := [2]string{a["operation_id"].(string), b["operation_id"].(string)}
	st := h.call("facts.status", args{})
	h.call("facts.open", args{"storage_identity": st["storage_identity"], "writers_stopped": true, "reconciled": true})
	put := args{"operation_id": "paid", "key": "one", "expected_revision": "0", "value": args{"n": 1}}
	h.call("facts.put", put)
	stop()
	read := func(t *testing.T, dir string) {
		t.Helper()
		h, stop := start(t, dir, readConfig(t, dir))
		defer stop()
		for i, want := range []string{"PRIMARY", "EXTRA"} {
			r := h.call("record.result", args{"operation_id": ops[i]})
			if r["value"].(args)["text"] != want {
				t.Fatal("wrong historical receipt")
			}
		}
		st := h.call("facts.inspect", args{})
		if st["attached"] != false {
			t.Fatal("inherited fact writer")
		}
		if h.call("facts.review", args{"previous_writer": st["previous_writer"], "operation_id": "paid"})["revision"] != "1" {
			t.Fatal("missing fact receipt")
		}
	}

	// Never continue with an old session after a crash. The only allowed
	// resume during restore is a fresh readback after both SQL commits.
	interrupt := func(t *testing.T, req RecoveryRequest, action, at string, lost bool) (RecoveryReport, error) {
		t.Helper()
		before := p.starts
		job := recoveryJob{RecoveryRequest: req, checkpoint: func(point string) error {
			if point == at {
				p.stop(t, syscall.SIGQUIT)
				p.start(t)
				if lost {
					return errors.New("lost reply")
				}
			}
			return nil
		}}
		r, e := job.run(t.Context(), action)
		if e != nil && !lost {
			requireSessionLoss(t, e)
		}
		if p.starts != before+1 || errors.Is(e, storage.ErrCommitUnknown) != lost ||
			lost && fault.Public(recoveryError(e)).Code != "COMMIT_UNKNOWN" {
			t.Fatal("unexpected restart or commit state", at, e)
		}
		return r, e
	}
	source := backupRequest(t, root)
	var verify RecoveryRequest
	var original rec.Owner
	for _, at := range []string{"before-manifest", "manifest-published"} {
		src := source
		src.Bundle = filepath.Join(t.TempDir(), "bundle")
		src.PinOut = filepath.Join(t.TempDir(), "pin")
		published := at == "manifest-published"
		if _, e := interrupt(t, src, "backup", at, published); e == nil {
			t.Fatal("reported backup success")
		}
		committedPair(t, true, true, ops)
		pin := strings.TrimSuffix(string(fileBytes(t, filepath.Join(src.PinOut, rec.ManifestPinName))), "\n")
		v := verifyRequest(src, pin)
		if !published {
			missing(t, filepath.Join(src.Bundle, rec.ManifestName))
			refuse(t, "verify", v)
		} else {
			original = mustRecovery(t, "verify", v).Original
			verify = v
		}
		refuse(t, "backup", src)
		t.Logf("A11 cluster phase=%s primary=true extra=true published=%t lost=%t", at, published, published)
	}
	for _, tc := range []struct {
		at                              string
		primary, extra, published, lost bool
	}{
		{"stage/extra", false, false, false, false},
		{"commit/extra", false, true, false, false},
		{"commit/primary", true, true, true, false},
		{"facts", true, true, true, false},
		{"before-bootstrap", true, true, false, false},
		{"bootstrap-published", true, true, true, true},
	} {
		if !t.Run(tc.at, func(t *testing.T) {
			p.fresh(t)
			req := newBranch(t, verify)
			r, e := interrupt(t, req, "restore", tc.at, tc.lost)
			if (e == nil) != (tc.published && !tc.lost) {
				t.Fatal("unexpected publication result", e)
			}
			committedPair(t, tc.primary, tc.extra, ops)
			// A new directory does not make a committed database disposable.
			if tc.extra {
				wrong := newBranch(t, verify)
				refuse(t, "restore", wrong)
				missing(t, filepath.Join(wrong.Root, "workspace.json"))
				committedPair(t, tc.primary, tc.extra, ops)
			}
			if !tc.published {
				missing(t, filepath.Join(req.Root, "workspace.json"))
				refuse(t, "check-restore", req)
				if _, e := Init(t.Context(), req.Root, Config{App: "cluster", Driver: "postgres"}); e == nil {
					t.Fatal("activated unfinished copy")
				}
			} else {
				if tc.lost {
					r = mustRecovery(t, "check-restore", req)
				}
				checkPublished(t, req, r)
				read(t, req.Root)
				refuse(t, "check-restore", req)
			}
			refuse(t, "restore", req)
			mustRecovery(t, "verify", verify)
			t.Logf("A11 cluster phase=%s primary=%t extra=%t published=%t lost=%t", tc.at, tc.primary, tc.extra, tc.published, tc.lost)
		}) {
			t.FailNow()
		}
	}
	p.partition(t, verify, ops, st["storage_identity"].(string), original)
	committedPair(t, true, true, ops)
	read(t, root)
	p.fresh(t)
	retry := newBranch(t, verify)
	r := mustRecovery(t, "restore", retry)
	checkPublished(t, retry, r)
	read(t, retry.Root)
	if p.starts != 9 {
		t.Fatal("missing WAL recovery")
	}
	t.Logf("A11 cluster restarts=%d verified_source=true fresh_restore=true", p.starts-1)
}
