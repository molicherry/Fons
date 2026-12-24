//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"path/filepath"
	"testing"
	"time"

	"fons.dev/fons/internal/core"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/testdb"
)

func TestRecoveryHistoricalRetirement(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			ctx := t.Context()
			root := t.TempDir()
			if driver == "postgres" {
				t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
			}
			v, e := Init(ctx, root, Config{App: "history", Driver: driver, Tasks: true, Events: true})
			if e != nil {
				t.Fatal(e)
			}
			r := backupRequest(t, root)
			o, stop := start(t, root, v)
			oldNamespace := o.h.primary.Namespace()
			old := o.save("one", "0", "before")
			o.wait("event.status", args{"source_id": "primary"}, "acknowledged_sequence", "1")
			o.reject("record.cleanup", args{"storage_identity": v.StorageID, "now_ms": "9999999999999"}, "INVALID_ARGUMENT")
			o.reject("event.status", args{"source_id": "primary", "source_namespace": v.StorageID + "." + core.Identity()}, "INVALID_ARGUMENT")
			o.call("record.cleanup", args{"storage_identity": v.StorageID})
			o.call("record.result", args{"operation_id": old["operation_id"]})
			stop()
			cutoff := time.Now().Add((ex.RetentionMS + 1) * time.Millisecond)
			clock := func() time.Time { return cutoff }
			b := mustRecovery(t, "backup", r)
			if driver == "postgres" {
				t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
			}
			dst := newBranch(t, verifyRequest(r, b.Pin))
			mustRecovery(t, "restore", dst)
			o, stop = start(t, dst.Root, readConfig(t, dst.Root))
			now := o.save("two", "0", "after")
			o.wait("event.status", args{"source_id": "primary"}, "acknowledged_sequence", "1")
			selector := args{"source_id": "primary", "source_namespace": oldNamespace}
			if o.call("event.status", selector)["retention_floor"] != "1" {
				t.Fatal("wrong historical floor")
			}
			request := args{"source_id": "primary", "source_namespace": oldNamespace, "new_floor": "2", "operation_id": "old.events"}
			o.reject("event.retire", request, "CONFLICT")
			o.reject("event.retire", args{"source_id": "primary", "source_namespace": core.Identity() + "." + core.Identity(), "new_floor": "2", "operation_id": "wrong"}, "INVALID_ARGUMENT")
			if e = o.h.retireEvents(ctx, o.h.primary, oldNamespace, "old.events", 2, clock); e != nil {
				t.Fatal(e)
			}
			// Retrying the committed retirement with a rolled-back wall clock
			// confirms the original operation, never affecting the new stream.
			o.call("event.retire", request)
			o.reject("event.retire", args{"source_id": "primary", "new_floor": "2", "operation_id": "old.events"}, "CONFLICT")
			if o.call("event.status", selector)["retention_floor"] != "2" || o.call("event.status", args{"source_id": "primary"})["retention_floor"] != "1" {
				t.Fatal("cross-stream retirement")
			}
			for _, want := range []int64{1, 0} {
				n, e := o.h.cleanupRecords(ctx, v.StorageID, clock)
				if e != nil || n != want {
					t.Fatal("receipt retirement", n, e)
				}
			}
			o.reject("record.result", args{"operation_id": old["operation_id"]}, "NOT_FOUND")
			o.reject("record.put", old, "CONFLICT")
			o.call("record.put", now)
			o.call("record.result", args{"operation_id": now["operation_id"]})
			if o.call("execution.status", args{})["event_effects"] != "2" {
				t.Fatal("duplicate effect")
			}
			stop()
			r.Root = dst.Root
			r.Bundle = filepath.Join(t.TempDir(), "after-cleanup")
			b = mustRecovery(t, "backup", r)
			if b.EventEffects != 2 || b.Databases[0].Receipts != 1 || len(b.Databases[0].Windows) != 1 {
				t.Fatal("lost retention watermark")
			}
			if driver == "postgres" {
				t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
			}
			dst = newBranch(t, verifyRequest(r, b.Pin))
			mustRecovery(t, "restore", dst)
			o, stop = start(t, dst.Root, readConfig(t, dst.Root))
			o.call("record.result", args{"operation_id": now["operation_id"]})
			o.reject("record.result", args{"operation_id": old["operation_id"]}, "CONFLICT")
			if o.call("event.status", selector)["retention_floor"] != "2" {
				t.Fatal("watermark regressed")
			}
			stop()
		})
	}
}
