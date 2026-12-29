//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	rec "fons.dev/fons/internal/recovery"
	"fons.dev/fons/internal/storage/redis"
	"fons.dev/fons/internal/testdb"
)

func TestRecoveryFactIsolation(t *testing.T) {
	ctx := t.Context()
	src := testdb.StartRedis(t, "facts")
	t.Setenv("FONS_FACTS", src.URL)
	root := t.TempDir()
	v, e := Init(ctx, root, Config{App: "cut", Driver: "sqlite", Facts: true})
	if e != nil {
		t.Fatal(e)
	}
	o, stop := start(t, root, v)
	status := o.call("facts.status", args{})
	id := status["storage_identity"].(string)
	o.call("facts.open", args{"storage_identity": id, "writers_stopped": true, "reconciled": true})
	o.call("facts.put", args{"operation_id": "one", "key": "doc", "expected_revision": "0", "value": args{"n": 1}})
	own := o.h.raw.Ownership()
	stop()
	r := backupRequest(t, root)
	mutate := func(ctx context.Context, where string, owner rec.Owner) {
		t.Helper()
		writer, e := redis.InspectWriter(ctx, where, id)
		if e != nil {
			t.Fatal(e)
		}
		f, e := redis.OpenFacts(ctx, where, owner.For(v.App, v.StorageID), redis.Maintenance{StorageID: id, PreviousWriter: writer, WritersStopped: true, Reconciled: true})
		if e != nil {
			t.Fatal(e)
		}
		if e = f.Close(); e != nil {
			t.Fatal(e)
		}
	}
	inject := func(action string, req RecoveryRequest, at string, fn func()) {
		t.Helper()
		reached := false
		j := recoveryJob{RecoveryRequest: req, checkpoint: func(p string) error {
			if at == p {
				reached = true
				fn()
			}
			return nil
		}}
		if _, e := j.run(ctx, action); !reached || e == nil {
			t.Fatalf("missed %s %t %v", at, reached, e)
		}
	}
	inject("backup", r, "before-manifest", func() { mutate(ctx, src.URL, rec.Ownership(own)) })
	missing(t, filepath.Join(r.Bundle, rec.ManifestName))
	r.Bundle = filepath.Join(t.TempDir(), "stable")
	b := mustRecovery(t, "backup", r)
	verify := verifyRequest(r, b.Pin)
	bad := newBranch(t, verify)
	refuse(t, "restore", bad) // original server cannot become a restore target
	missing(t, bad.Root)
	for _, test := range []string{"restarted-after-primary", "lost-after-facts", "replaced-before-bootstrap"} {
		t.Run(test, func(t *testing.T) {
			target := testdb.StartRedis(t, "facts")
			t.Setenv("FONS_FACTS", target.URL)
			dst := newBranch(t, verify)
			switch test {
			case "restarted-after-primary":
				inject("restore", dst, "commit/primary", func() { target.Kill(); target.Start() })
			case "lost-after-facts":
				inject("restore", dst, "facts", target.Kill)
			case "replaced-before-bootstrap":
				inject("restore", dst, "before-bootstrap", func() {
					var result RecoveryReport
					if e := json.Unmarshal(fileBytes(t, filepath.Join(dst.Root, "recovery.json")), &result); e != nil || result.Restored == nil {
						t.Fatal("missing staged report", e)
					}
					mutate(ctx, target.URL, *result.Restored)
				})
			}
			missing(t, filepath.Join(dst.Root, "workspace.json"))
			refuse(t, "restore", dst)
			mustRecovery(t, "verify", verify)
		})
	}
	t.Run("published-restart", func(t *testing.T) {
		target := testdb.StartRedis(t, "facts")
		t.Setenv("FONS_FACTS", target.URL)
		dst := newBranch(t, verify)
		result := mustRecovery(t, "restore", dst)
		target.Kill()
		refuse(t, "check-restore", dst)
		target.Start()
		checkPublished(t, dst, result)
		mutate(ctx, target.URL, *result.Restored)
		if reason := refuse(t, "check-restore", dst); reason != "recovery.restored-facts" {
			t.Fatal(reason)
		}
	})
}
