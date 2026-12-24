//go:build fons_media && fons_recovery && fons_data && fons_web && linux && amd64

package workspace

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"fons.dev/fons/internal/fault"
	rec "fons.dev/fons/internal/recovery"
	"fons.dev/fons/internal/storage/redis"
)

// The controller creates a checksummed cluster in a new image. The guest
// has no TCP interface, shared filesystem or access to host processes.
func mediaPostgres(t *testing.T, mode string) *recoveryCluster {
	t.Helper()
	mediaDevice(t, 80000, 98304)
	if os.Geteuid() != 0 || !strings.Contains(string(fileBytes(t, "/proc/cmdline")), "fons.pg-media=1") {
		t.Fatal("requires the private PostgreSQL guest")
	}
	p := &recoveryCluster{bin: "/usr/lib/postgresql/17/bin", dir: medium + "/pg", socket: "/tmp/pg"}
	var st syscall.Stat_t
	if err := syscall.Lstat(p.dir, &st); err != nil || st.Mode&syscall.S_IFMT != syscall.S_IFDIR || st.Uid == 0 || st.Gid == 0 {
		t.Fatal("unprivileged cluster owner required", err)
	}
	p.guest = &syscall.Credential{Uid: st.Uid, Gid: st.Gid}
	if os.Mkdir(p.socket, 0700) != nil || os.Chown(p.socket, int(st.Uid), int(st.Gid)) != nil {
		t.Fatal("guest socket directory")
	}
	p.start(t)
	c := p.connect(t, "postgres")
	defer c.Close(context.Background())
	var checksums bool
	if err := c.QueryRow(t.Context(), "SELECT current_setting('data_checksums')='on'").Scan(&checksums); err != nil || !checksums {
		t.Fatal("PostgreSQL checksums", err)
	}
	switch mode {
	case "seed":
		if _, err := c.Exec(t.Context(), "CREATE TABLE media_witness (point text PRIMARY KEY)"); err != nil {
			t.Fatal(err)
		}
	case "interrupt":
		// Commit an independent WAL control even when both application
		// transactions will be interrupted before their commit.
		if _, err := c.Exec(t.Context(), "INSERT INTO media_witness VALUES ($1)", os.Getenv("MEDIA_POINT")); err != nil {
			t.Fatal(err)
		}
	case "inspect":
		var point string
		if err := c.QueryRow(t.Context(), "SELECT point FROM media_witness").Scan(&point); err != nil || point != os.Getenv("MEDIA_POINT") {
			t.Fatal("WAL control missing", err)
		}
		log := fileBytes(t, p.socket+"/test-00.log")
		if !bytes.Contains(log, []byte("automatic recovery in progress")) || !bytes.Contains(log, []byte("redo done at")) {
			t.Fatal("missing WAL replay", string(log))
		}
	}
	return p
}

func (p *recoveryCluster) guestStores(t *testing.T, name string) {
	t.Helper()
	t.Setenv("FONS_PRIMARY", p.db(name+"_main"))
	t.Setenv("FONS_SOURCE_EXTRA", p.db(name+"_extra"))
	t.Setenv("FONS_FACTS", guestFacts(t, name, false))
}

func seedPostgresMedia(t *testing.T, p *recoveryCluster, source RecoveryRequest) {
	t.Helper()
	c := p.connect(t, "postgres")
	for _, name := range []string{"origin", "target", "retry"} {
		for _, suffix := range []string{"_main", "_extra"} {
			if _, err := c.Exec(t.Context(), "CREATE DATABASE "+name+suffix); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := c.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.guestStores(t, "origin")
	cfg, err := Init(t.Context(), source.Root, Config{App: "joint", Driver: "postgres", Sources: true, Facts: true})
	if err != nil {
		t.Fatal(err)
	}
	o, stop := start(t, source.Root, cfg)
	o.call("source.register", args{"source_id": "extra", "connection_ref": "FONS_SOURCE_EXTRA", "operation_id": "register.extra"})
	a := o.save("base", "0", "primary")
	o.bind(records.Owner, records.ID, "extra", "1")
	b := o.save("one", "0", "durable")
	st := o.call("facts.status", args{})
	o.call("facts.open", args{"storage_identity": st["storage_identity"], "writers_stopped": true, "reconciled": true})
	checkFact(t, o.call("facts.put", factInput("first", "0", "first")), "1", "first")
	stop()
	ops := [2]string{a["operation_id"].(string), b["operation_id"].(string)}
	committedPair(t, true, true, ops)
	overwrite(t, medium+"/ids", []byte(ops[0]+"\n"+ops[1]))
	overwrite(t, medium+"/canary", make([]byte, 4096))
	report := mustRecovery(t, "backup", source)
	pin := strings.TrimSpace(string(fileBytes(t, filepath.Join(source.PinOut, rec.ManifestPinName))))
	if pin != report.Pin {
		t.Fatal("missing independent manifest pin")
	}
	mustRecovery(t, "verify", verifyRequest(source, pin))
	p.stop(t, syscall.SIGINT)
	d, err := os.Open(medium)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err = unix.Syncfs(int(d.Fd())); err != nil {
		t.Fatal(err)
	}
	fmt.Println("F3_PIN", pin)
}

func interruptPostgresMedia(t *testing.T, p *recoveryCluster, source, dst RecoveryRequest, point string) {
	t.Helper()
	if point == "pg-ack" {
		p.guestStores(t, "origin")
		o, stop := start(t, source.Root, readConfig(t, source.Root))
		defer stop()
		st := o.call("facts.inspect", args{})
		o.call("facts.open", args{"storage_identity": st["storage_identity"], "previous_writer": st["previous_writer"], "writers_stopped": true, "reconciled": true})
		o.save("live", "0", "confirmed")
		checkFact(t, o.call("facts.put", factInput("second", "1", "second")), "2", "second")
		dirtyCanary(t)
		mediaSignal(t, "CUT")
		t.Fatal("continued after confirmed live fact")
	}
	p.guestStores(t, "target")
	at := strings.TrimPrefix(point, "pg-")
	armed := false
	job := recoveryJob{RecoveryRequest: dst, checkpoint: func(step string) error {
		if step != at {
			return nil
		}
		if os.Getenv("MEDIA_FAULT") == "eio" {
			armed = true
			mediaSignal(t, "ARM")
		} else {
			dirtyCanary(t)
			mediaSignal(t, "CUT")
		}
		return nil
	}}
	_, err := job.run(t.Context(), "restore")
	if err == nil || !armed {
		t.Fatal("did not interrupt restore", err)
	}
	e := fault.Public(recoveryError(err))
	log := fileBytes(t, p.socket+"/test-00.log")
	if e.Code != "COMMIT_UNKNOWN" || e.Retry != "reconcile" || !bytes.Contains(log, []byte("Input/output error")) {
		t.Fatal("missing failed SQL commit", e, string(log))
	}
	fmt.Println("F3_ERROR", e.Code)
	mediaSignal(t, "CUT")
	t.Fatal("continued after failed SQL commit")
}

func TestRecoveryPostgresMediaGuest(t *testing.T) {
	mode, point := os.Getenv("MEDIA_MODE"), os.Getenv("MEDIA_POINT")
	p := mediaPostgres(t, mode)
	source := RecoveryRequest{PinOut: "/tmp/pin", Root: medium + "/origin", Bundle: medium + "/backup", KeyID: "guest.1", Host: "/host", Operation: "pg.1", Stopped: true}
	if mode == "seed" {
		seedPostgresMedia(t, p, source)
		return
	}
	verify := verifyRequest(source, os.Getenv("MEDIA_PIN"))
	dst := verify
	dst.Root, dst.Operation, dst.Stopped = medium+"/target", "target.1", true
	if mode == "interrupt" {
		interruptPostgresMedia(t, p, source, dst, point)
		return
	}
	if mode != "inspect" || !bytes.Equal(fileBytes(t, medium+"/canary"), make([]byte, 4096)) {
		t.Fatal("unexpected reboot state")
	}
	verified := mustRecovery(t, "verify", verify)
	if verified.Facts == nil || verified.Facts.Objects != 1 || verified.Facts.Receipts != 1 || verified.Facts.Service != "8.0.2" {
		t.Fatal("incomplete recovery set")
	}
	ids := strings.Split(string(fileBytes(t, medium+"/ids")), "\n")
	if len(ids) != 2 {
		t.Fatal("operation controls")
	}
	ops := [2]string{ids[0], ids[1]}
	// Check both SQL pairs before any application can run a migration.
	p.guestStores(t, "origin")
	checkPair(t, true, true, ops, point == "pg-ack")
	origin := os.Getenv("FONS_FACTS")
	p.guestStores(t, "target")
	published := point == "pg-bootstrap-published"
	facts := published || point == "pg-before-bootstrap" || point == "pg-facts"
	primary := facts || point == "pg-commit/primary"
	extra := primary || point == "pg-commit/extra"
	committedPair(t, primary, extra, ops)
	writer, err := redis.InspectWriter(t.Context(), os.Getenv("FONS_FACTS"), verified.Facts.Storage)
	if err != nil || (writer != "") != facts {
		t.Fatal("unexpected target fact store", err)
	}
	if facts {
		stagedFact(t, dst.Root, "pgx", verified.Facts.Storage, writer)
	}
	if published {
		report := mustRecovery(t, "check-restore", dst)
		checkPublished(t, dst, report)
		guestReview(t, dst.Root, false, false)
		refuse(t, "check-restore", dst)
	} else {
		missing(t, filepath.Join(dst.Root, "workspace.json"))
		refuse(t, "check-restore", dst)
		if point != "pg-ack" {
			if _, err := Init(t.Context(), dst.Root, Config{App: "joint", Driver: "postgres", Sources: true, Facts: true}); err == nil {
				t.Fatal("adopted a partial restore")
			}
		}
	}
	if point != "pg-ack" {
		// Empty facts must not hide an occupied SQL database, and a
		// populated fact service must not short-circuit the SQL check.
		if facts {
			t.Setenv("FONS_FACTS", guestFacts(t, "unused", false))
		}
		refuse(t, "restore", dst)
		if extra {
			other := dst
			other.Root = medium + "/occupied"
			refuse(t, "restore", other)
			missing(t, filepath.Join(other.Root, "workspace.json"))
			committedPair(t, primary, extra, ops)
		}
	}
	t.Setenv("FONS_PRIMARY", p.db("origin_main"))
	t.Setenv("FONS_SOURCE_EXTRA", p.db("origin_extra"))
	t.Setenv("FONS_FACTS", origin)
	guestReview(t, source.Root, point == "pg-ack", false)
	p.guestStores(t, "retry")
	dst.Root, dst.Operation = medium+"/retry", "retry.1"
	restored := mustRecovery(t, "restore", dst)
	checkPublished(t, dst, restored)
	committedPair(t, true, true, ops)
	guestReview(t, dst.Root, false, false)
	mustRecovery(t, "verify", verify)
	p.stop(t, syscall.SIGINT)
	fmt.Printf("F3_SQL primary=%t extra=%t facts=%t published=%t later=%t wal=true retry=true\n", primary, extra, facts, published, point == "pg-ack")
}
