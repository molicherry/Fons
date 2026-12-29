//go:build fons_media && fons_recovery && fons_data && fons_web && linux && amd64

package workspace

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fons.dev/fons/internal/fault"
	rec "fons.dev/fons/internal/recovery"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/redis"
	"fons.dev/fons/internal/storage/sqlite"
)

// The only persistent files of this process are on the guest's private
// block device. The socket, log and independent pin are on the initramfs.
func guestFacts(t *testing.T, name string, damaged bool) string {
	t.Helper()
	dir := medium + "/aof-" + name
	socket := "/tmp/" + name + ".sock"
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "/bin/redis-server", "--port", "0", "--unixsocket", socket,
		"--unixsocketperm", "700", "--dir", dir, "--save", "", "--maxmemory", "32mb", "--appendonly", "yes",
		"--appendfsync", "always", "--no-appendfsync-on-rewrite", "no", "--aof-load-truncated", "no",
		"--maxmemory-policy", "noeviction")
	cmd.Env = []string{"PATH=/bin", "LD_LIBRARY_PATH=/lib64", "LC_ALL=C"}
	if damaged {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		bad := exec.CommandContext(ctx, cmd.Path, cmd.Args[1:]...)
		bad.Env = cmd.Env
		log, e := bad.CombinedOutput()
		if e == nil || ctx.Err() != nil || !bytes.Contains(log, []byte("Unexpected end of file reading the append only file")) {
			t.Fatal("truncated AOF did not fail closed", e)
		}
		return "unix://" + socket
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	until := time.Now().Add(10 * time.Second)
	for time.Now().Before(until) {
		c, err := net.DialTimeout("unix", socket, 100*time.Millisecond)
		if err == nil {
			_ = c.SetDeadline(time.Now().Add(time.Second))
			_, _ = fmt.Fprint(c, "PING\r\n")
			reply, _ := bufio.NewReader(c).ReadString('\n')
			_ = c.Close()
			if reply == "+PONG\r\n" {
				return "unix://" + socket
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("Redis unavailable inside guest")
	return ""
}

// Damage only a new copy, while the original AOF is still offline.
func truncatedFacts(t *testing.T) string {
	t.Helper()
	dir := medium + "/aof-broken"
	if err := os.CopyFS(dir, os.DirFS(medium+"/aof-target")); err != nil {
		t.Fatal(err)
	}
	logs, err := filepath.Glob(dir + "/appendonlydir/*.incr.aof")
	if err != nil || len(logs) != 1 {
		t.Fatal("missing increment", err)
	}
	st, err := os.Stat(logs[0])
	if err != nil || st.Size() < 64 {
		t.Fatal("missing fact write", err)
	}
	if err = os.Truncate(logs[0], st.Size()-16); err != nil {
		t.Fatal(err)
	}
	return guestFacts(t, "broken", true)
}

func factInput(id, expected, value string) args {
	return args{"operation_id": id, "key": "one", "expected_revision": expected, "value": args{"text": value}}
}

func checkFact(t *testing.T, v args, revision, text string) {
	t.Helper()
	if v["revision"] != revision || v["value"].(args)["text"] != text {
		t.Fatal("fact or receipt changed")
	}
}

// Inspect the staged Redis service even when there is no bootstrap file.
// Use the committed SQL owner and a read-only receipt check. Do not start
// the application or attach a writer just to inspect an incomplete target.
func stagedFact(t *testing.T, root, kind, id, writer string) {
	t.Helper()
	ctx := t.Context()
	dsn := os.Getenv("FONS_PRIMARY")
	if kind == "sqlite" {
		u := sqlite.FileURL(Location(root))
		u.RawQuery = "mode=ro"
		dsn = u.String()
	}
	db, err := sql.Open(kind, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var o storage.Ownership
	err = db.QueryRowContext(ctx, `SELECT app_id, storage_identity, owner_lineage, owner_term, host_epoch
 FROM fons_ownership WHERE slot=1 AND format_version=1`).Scan(&o.AppID, &o.StorageIdentity, &o.OwnerLineage, &o.OwnerTerm, &o.HostEpoch)
	if err != nil || o.AppID != "joint" || o.OwnerTerm != 1 {
		t.Fatal("restored SQL owner", err)
	}
	address := os.Getenv("FONS_FACTS")
	image, err := redis.CaptureFacts(ctx, address, o, id)
	if err != nil || rec.Ownership(image.Owner) != rec.Ownership(o) || image.Objects != 1 || image.Receipts != 1 || image.Service != "8.0.2" {
		t.Fatal("incomplete staged facts", err)
	}
	item, err := redis.InspectReceipt(ctx, address, o, id, writer, "first")
	if err != nil || item.Key != "one" || item.Revision != 1 || string(item.Value) != `{"text":"first"}` {
		t.Fatal("staged receipt mismatch", err)
	}
	fmt.Println("F3_RECEIPT verified")
}

// Review before attaching, then check the original receipt and current value
// independently. A receipt replay cannot roll the live value back.
func guestReview(t *testing.T, root string, later, advance bool) {
	t.Helper()
	o, stop := start(t, root, readConfig(t, root))
	defer stop()
	st := o.call("facts.inspect", args{})
	if st["attached"] != false || st["initialized"] != true || st["previous_writer"] == "" {
		t.Fatal("missing detached writer")
	}
	replay := factInput("first", "0", "first")
	o.reject("facts.put", replay, "NOT_READY")
	review := func(op string) args {
		return o.call("facts.review", args{"operation_id": op, "previous_writer": st["previous_writer"]})
	}
	checkFact(t, review("first"), "1", "first")
	rev, value := "1", "first"
	if later {
		rev, value = "2", "second"
		checkFact(t, review("second"), rev, value)
	}
	o.call("facts.open", args{"storage_identity": st["storage_identity"], "previous_writer": st["previous_writer"], "writers_stopped": true, "reconciled": true})
	checkFact(t, o.call("facts.put", replay), "1", "first")
	checkFact(t, o.call("facts.get", args{"key": "one"}), rev, value)
	if !later {
		o.reject("facts.receipt", args{"operation_id": "second"}, "NOT_FOUND")
	}
	if o.call("record.get", args{"record_id": "one"})["text"] != "DURABLE" {
		t.Fatal("SQL effect changed")
	}
	if advance {
		checkFact(t, o.call("facts.put", factInput("second", "1", "second")), "2", "second")
		dirtyCanary(t)
		mediaSignal(t, "CUT")
	}
}

// The independent controller holds the pre-cut manifest pin. Each service
// uses a separate socket and persistent directory, all inside the guest.
func guestRedisCut(t *testing.T, mode, point string) {
	ctx := t.Context()
	source := RecoveryRequest{Root: medium + "/joint", Bundle: medium + "/set", PinOut: "/tmp/joint-pin", KeyID: "guest.1", Host: "/host", Operation: "joint.1", Stopped: true}
	target := func(pin string) RecoveryRequest {
		v := verifyRequest(source, pin)
		v.Root, v.Operation, v.Stopped = medium+"/branch", "branch.1", true
		return v
	}
	if mode == "interrupt" {
		t.Setenv("FONS_FACTS", guestFacts(t, "origin", false))
		cfg, err := Init(ctx, source.Root, Config{App: "joint", Driver: "sqlite", Facts: true})
		if err != nil {
			t.Fatal(err)
		}
		o, stop := start(t, source.Root, cfg)
		o.save("one", "0", "durable")
		st := o.call("facts.status", args{})
		o.call("facts.open", args{"storage_identity": st["storage_identity"], "writers_stopped": true, "reconciled": true})
		checkFact(t, o.call("facts.put", factInput("first", "0", "first")), "1", "first")
		stop()
		b := mustRecovery(t, "backup", source)
		pin := strings.TrimSpace(string(fileBytes(t, filepath.Join(source.PinOut, rec.ManifestPinName))))
		if b.Pin != pin || b.Facts == nil || b.Facts.Service != "8.0.2" {
			t.Fatal("joint backup inputs")
		}
		fmt.Println("F3_PIN", pin)
		if point == "redis-ack" {
			guestReview(t, source.Root, false, true)
			t.Fatal("continued after acknowledged write")
		}
		t.Setenv("FONS_FACTS", guestFacts(t, "target", false))
		at := map[string]string{"redis-staged": "facts", "redis-published": "bootstrap-published", "redis-commit": "commit/primary"}[point]
		armed := false
		j := recoveryJob{RecoveryRequest: target(pin), checkpoint: func(step string) error {
			if step == at {
				if point == "redis-commit" {
					armed = true
					mediaSignal(t, "ARM")
				} else {
					dirtyCanary(t)
					mediaSignal(t, "CUT")
				}
			}
			return nil
		}}
		_, err = j.run(ctx, "restore")
		e := fault.Public(recoveryError(err))
		if !armed || e.Code != "COMMIT_UNKNOWN" || e.Retry != "reconcile" {
			t.Fatal("unconfirmed AOF write", e)
		}
		fmt.Println("F3_ERROR", e.Code)
		mediaSignal(t, "CUT")
		t.Fatal("continued after failure")
	}
	if mode != "inspect" || !bytes.Equal(fileBytes(t, medium+"/canary"), make([]byte, 4096)) {
		t.Fatal("unverified reboot")
	}
	pin := os.Getenv("MEDIA_SECOND")
	verified := mustRecovery(t, "verify", verifyRequest(source, pin))
	if verified.Facts == nil || verified.Facts.Objects != 1 || verified.Facts.Receipts != 1 || verified.Facts.Service != "8.0.2" {
		t.Fatal("invalid backup")
	}
	t.Setenv("FONS_FACTS", guestFacts(t, "origin", false))
	later := point == "redis-ack"
	guestReview(t, source.Root, later, false)
	dst := target(pin)
	published := point == "redis-published"
	if !published {
		missing(t, filepath.Join(dst.Root, "workspace.json"))
		refuse(t, "check-restore", dst)
	}
	if published {
		t.Setenv("FONS_FACTS", truncatedFacts(t))
		refuse(t, "check-restore", dst)
		fmt.Println("F3_AOF rejected")
	}
	if published || point == "redis-staged" {
		address := guestFacts(t, "target", false)
		t.Setenv("FONS_FACTS", address)
		writer, err := redis.InspectWriter(ctx, address, verified.Facts.Storage)
		if err != nil || writer == "" {
			t.Fatal("missing target AOF", err)
		}
		stagedFact(t, dst.Root, "sqlite", verified.Facts.Storage, writer)
		if published {
			r := mustRecovery(t, "check-restore", dst)
			checkPublished(t, dst, r)
			guestReview(t, dst.Root, false, false)
			refuse(t, "check-restore", dst)
		}
	}
	t.Setenv("FONS_FACTS", guestFacts(t, "retry", false))
	if !later {
		refuse(t, "restore", dst)
		if !published {
			if _, err := Init(ctx, dst.Root, Config{App: "joint", Driver: "sqlite", Facts: true}); err == nil {
				t.Fatal("adopted partial restore")
			}
		}
	}
	dst.Root, dst.Operation = medium+"/retry", "retry.1"
	restored := mustRecovery(t, "restore", dst)
	checkPublished(t, dst, restored)
	guestReview(t, dst.Root, false, false)
	mustRecovery(t, "verify", verifyRequest(source, pin))
	revision := 1
	if later {
		revision = 2
	}
	fmt.Printf("F3_FACTS published=%t source=%d retry=1 replay=1 detached=true redis=8.0.2\n", published, revision)
}
