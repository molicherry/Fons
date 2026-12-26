//go:build fons_media && fons_recovery && fons_data && fons_web && linux && amd64

package workspace

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	problem "fons.dev/fons/internal/fault"
	rec "fons.dev/fons/internal/recovery"
)

// This build is only for tests/f3/media.py. Refuse to write outside its
// fresh, bounded guest filesystem. No real device path is opened here.
const medium = "/mnt"

func mediaDevice(t *testing.T, minBlocks, maxBlocks uint64) {
	t.Helper()
	var st unix.Statfs_t
	if !strings.Contains(string(fileBytes(t, "/proc/cmdline")), "fons.media=1") ||
		unix.Statfs(medium, &st) != nil || st.Type != unix.EXT4_SUPER_MAGIC || st.Bsize != 4096 ||
		st.Blocks < minBlocks || st.Blocks > maxBlocks || os.Getenv("FONS_F3_HOST") != "/host" {
		t.Fatal("requires the disposable media guest")
	}
}

func fillDevice(t *testing.T) {
	t.Helper()
	f, err := os.OpenFile(medium+"/fill", os.O_EXCL|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var n int64
	for _, size := range []int64{1 << 20, 4096} {
		for n < 64<<20 {
			err = unix.Fallocate(int(f.Fd()), 0, n, size)
			if errors.Is(err, unix.ENOSPC) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			n += size
		}
	}
	if n < 32<<20 || !errors.Is(err, unix.ENOSPC) || f.Sync() != nil {
		t.Fatal("missing ENOSPC", n, err)
	}
	fmt.Println("F3_FULL", n)
}

// An aligned direct write to an existing canary bypasses the guest page
// cache. Deliberately omit fsync. The next boot must see the old bytes.
func dirtyCanary(t *testing.T) {
	t.Helper()
	fd, err := unix.Open(medium+"/canary", unix.O_WRONLY|unix.O_DIRECT, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	buf, err := unix.Mmap(-1, 0, 4096, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_PRIVATE|unix.MAP_ANON)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Munmap(buf)
	// Only this boot's direct write may stop the test disk. In particular,
	// a dirty database page is not evidence that the control was lost.
	marker := os.Getenv("MEDIA_CANARY")
	if len(marker) != 32 {
		t.Fatal("missing device control")
	}
	copy(buf, marker)
	if n, err := unix.Pwrite(fd, buf, 0); n != len(buf) || err != nil {
		t.Fatal("canary", n, err)
	}
}

func mediaSignal(t *testing.T, what string) {
	t.Helper()
	fmt.Println("F3_" + what)
	var reply string
	if _, err := fmt.Scanln(&reply); err != nil || reply != "ack" || what == "CUT" {
		t.Fatal("unexpected controller response", what, err)
	}
}

func TestRecoveryMediaGuest(t *testing.T) {
	mediaDevice(t, 8192, 16384)
	ctx := t.Context()
	source := RecoveryRequest{PinOut: "/tmp/pin", Root: medium + "/source", Bundle: medium + "/backup", KeyID: "guest.1", Host: "/host", Operation: "source.1", Stopped: true}
	mode, point, fault := os.Getenv("MEDIA_MODE"), os.Getenv("MEDIA_POINT"), os.Getenv("MEDIA_FAULT")
	if strings.HasPrefix(point, "redis-") {
		guestRedisCut(t, mode, point)
		return
	}
	if mode == "seed" {
		overwrite(t, medium+"/canary", make([]byte, 4096))
		cfg, err := Init(ctx, source.Root, Config{App: "media", Driver: "sqlite"})
		if err != nil {
			t.Fatal(err)
		}
		host, stop := start(t, source.Root, cfg)
		host.save("one", "0", "durable")
		stop()
		r := mustRecovery(t, "backup", source)
		mustRecovery(t, "verify", verifyRequest(source, r.Pin))
		d, err := os.Open(medium)
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		if err = unix.Syncfs(int(d.Fd())); err != nil {
			t.Fatal(err)
		}
		pin := strings.TrimSpace(string(fileBytes(t, filepath.Join(source.PinOut, rec.ManifestPinName))))
		if pin != r.Pin {
			t.Fatal("backup digest")
		}
		fmt.Println("F3_PIN", pin)
		return
	}
	verify := verifyRequest(source, os.Getenv("MEDIA_PIN"))
	dest := verify
	dest.Root, dest.Operation, dest.Stopped = medium+"/target", "copy.1", true
	backup := point == "snapshot/primary" || point == "before-manifest" || point == "manifest-published"
	action, req, marker := "restore", dest, filepath.Join(dest.Root, "workspace.json")
	if backup {
		action, req = "backup", source
		req.Operation, req.Bundle = "backup.2", medium+"/second"
		marker = filepath.Join(req.Bundle, rec.ManifestName)
	}
	if mode == "interrupt" {
		j := recoveryJob{RecoveryRequest: req}
		reached := false
		j.checkpoint = func(step string) error {
			if step != point {
				return nil
			}
			reached = true
			if backup && point != "snapshot/primary" {
				fmt.Println("F3_PIN", strings.TrimSpace(string(fileBytes(t, filepath.Join(req.PinOut, rec.ManifestPinName)))))
			}
			switch fault {
			case "full":
				fillDevice(t)
			case "eio":
				mediaSignal(t, "ARM")
			case "stop":
				dirtyCanary(t)
				mediaSignal(t, "CUT")
			default:
				t.Fatal("unknown fault")
			}
			return nil
		}
		_, err := j.run(ctx, action)
		if !reached || err == nil {
			t.Fatal("missing device fault", point, fault, err)
		}
		expected, retry := "COMMIT_UNKNOWN", "reconcile"
		if point == "snapshot/primary" || point == "artifacts" {
			expected, retry = "RESOURCE_EXHAUSTED", "after-change"
			if fault == "eio" {
				expected = "NOT_READY"
			}
		}
		got := problem.Public(recoveryError(err))
		if got.Code != expected || got.Retry != retry {
			t.Fatal("unexpected error", got, err)
		}
		fmt.Println("F3_ERROR", got.Code)
		mediaSignal(t, "CUT")
		t.Fatal("continued after cut")
	}
	if mode != "inspect" {
		t.Fatal("unknown phase")
	}
	if !bytes.Equal(fileBytes(t, medium+"/canary"), make([]byte, 4096)) {
		t.Fatal("unexpected canary retention")
	}
	if fault == "full" {
		if e := os.Remove(medium + "/fill"); e != nil && !errors.Is(e, os.ErrNotExist) {
			t.Fatal(e)
		}
	}
	read := func(root string) {
		o, stop := start(t, root, readConfig(t, root))
		defer stop()
		got := o.call("record.get", args{"record_id": "one"})
		if got["revision"] != "1" || got["text"] != "DURABLE" {
			t.Fatal("effect mismatch", got)
		}
	}
	mustRecovery(t, "verify", verify)
	published := point == "manifest-published" || point == "bootstrap-published"
	if !published {
		missing(t, marker)
	}
	if backup {
		if published {
			mustRecovery(t, "verify", verifyRequest(req, os.Getenv("MEDIA_SECOND")))
		} else {
			refuse(t, "verify", verifyRequest(req, os.Getenv("MEDIA_SECOND")))
		}
	} else if published {
		r := mustRecovery(t, "check-restore", dest)
		checkPublished(t, dest, r)
		read(dest.Root)
		refuse(t, "check-restore", dest)
	} else {
		refuse(t, "check-restore", dest)
		if _, err := Init(ctx, dest.Root, Config{App: "media", Driver: "sqlite"}); err == nil {
			t.Fatal("adopted incomplete target")
		}
	}
	refuse(t, action, req)
	read(source.Root)
	dest.Root, dest.Operation = medium+"/retry", "retry.1"
	restored := mustRecovery(t, "restore", dest)
	checkPublished(t, dest, restored)
	read(dest.Root)
	mustRecovery(t, "verify", verify)
	fmt.Printf("F3_CHECK published=%t source=1 retry=1 reuse=false\n", published)
}
