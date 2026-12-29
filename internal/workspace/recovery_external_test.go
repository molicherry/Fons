//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fons.dev/fons/internal/modules/tasks"
	rec "fons.dev/fons/internal/recovery"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The target commits independently of the Host. It never receives a second
// request, even if the only surviving evidence lives outside the backup.
type durableTarget string

func (d durableTarget) TargetRef() string { return "target.receipts" }
func (d durableTarget) Apply(_ context.Context, s tasks.Step, v tasks.Spec) (string, error) {
	id := strings.Split(s.Key, ".")[2]
	proof := confirmedReceipt{Sent: tasks.Sent{ID: id, Number: 1, Policy: v.Policy, Target: s.Target, Key: s.Key, Digest: s.Digest}, Applied: true, Reference: "confirmed." + id}
	f, e := os.OpenFile(filepath.Join(string(d), v.Policy+".json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return "", e
	}
	if _, e = f.Write(encoded(proof)); e == nil {
		e = f.Sync()
	}
	if closeErr := f.Close(); e != nil || closeErr != nil {
		panic("target write failed")
	}
	if v.Policy == tasks.Manual {
		os.Exit(86)
	}
	return "", errors.New("reply lost")
}
func foreignQueue(h *Host) tasks.Queue {
	return tasks.Queue{Source: h.primary, Authorize: func(context.Context, storage.Tx, tasks.Spec, string) error { return nil }}
}
func sendOnce(t *testing.T, root string, d durableTarget) {
	ctx := t.Context()
	h, e := open(ctx, root, readConfig(t, root), false, "")
	if e != nil {
		t.Fatal(e)
	}
	defer h.close()
	for _, policy := range []string{tasks.Lookup, tasks.Manual} {
		q := foreignQueue(h)
		v := counterSpec(policy)
		v.Owner = "other.owner"
		v.Contract = "target.write"
		v.Release = "foreign/v1"
		v.Policy = policy
		v.Target = d.TargetRef()
		id, e := q.Submit(ctx, v)
		if e != nil {
			t.Fatal(e)
		}
		a, e := q.Claim(ctx)
		if e != nil || a == nil || a.Task.ID != id {
			t.Fatal("claim", e)
		}
		if e = q.RunExternal(ctx, *a, d); e != nil {
			t.Fatal(e)
		}
	}
	t.Fatal("no P9 cut")
}

func TestRecoveryExternal(t *testing.T) {
	if root := os.Getenv("FONS_TEST_P9_ROOT"); root != "" {
		sendOnce(t, root, durableTarget(os.Getenv("FONS_TEST_P9_TARGET")))
		return
	}
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			ctx := t.Context()
			root, remote := t.TempDir(), t.TempDir()
			if driver == "postgres" {
				t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
			}
			if _, e := Init(ctx, root, Config{App: "studio", Driver: driver, Tasks: true}); e != nil {
				t.Fatal(e)
			}
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRecoveryExternal$")
			cmd.Env = append(os.Environ(), "FONS_TEST_P9_ROOT="+root, "FONS_TEST_P9_TARGET="+remote)
			out, e := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(e, &exit) || exit.ExitCode() != 86 {
				t.Fatalf("missing P9 cut %s %v", out, e)
			}
			req := backupRequest(t, root)
			src := mustRecovery(t, "backup", req)
			if src.Pending != 2 || src.Active != 2 || src.TaskEffects != 0 {
				t.Fatal("inconsistent external inventory")
			}
			verify := verifyRequest(req, src.Pin)
			m, e := rec.ReadManifest(req.Bundle, src.Pin)
			if e != nil || len(m.Maintenance.Pending) != 2 {
				t.Fatal("public pending count", e)
			}
			if mustRecovery(t, "verify", verify).Pending != 2 {
				t.Fatal("missing pending")
			}
			if driver == "postgres" {
				t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
			}
			dst := newBranch(t, verify)
			if reason := refuse(t, "restore", dst); reason != "recovery.pending-external" {
				t.Fatal(reason)
			}
			missing(t, dst.Root)
			dst.Evidence = filepath.Join(t.TempDir(), "receipts.json")
			export := receiptExport{Version: "effect-receipts/v1", Pin: src.Pin}
			for _, policy := range []string{tasks.Manual, tasks.Lookup} {
				var proof confirmedReceipt
				data := fileBytes(t, filepath.Join(remote, policy+".json"))
				if e = json.Unmarshal(data, &proof); e != nil {
					t.Fatal(e)
				}
				if strings.Contains(string(encoded(m)), proof.Sent.Key) || strings.Contains(string(encoded(src)), proof.Sent.Target) {
					t.Fatal("target leaked")
				}
				export.Receipts = append(export.Receipts, proof)
			}
			slices.SortFunc(export.Receipts, func(a, b confirmedReceipt) int { return strings.Compare(a.Sent.ID, b.Sent.ID) })
			write := func(x receiptExport) {
				b := encoded(x)
				overwrite(t, dst.Evidence, b)
				dst.EvidencePin = rec.Digest(b)
			}
			for _, tc := range []string{"backup", "key", "digest", "target", "attempt", "negative", "reference", "duplicate", "partial", "pin"} {
				t.Run(tc, func(t *testing.T) {
					x := export
					x.Receipts = slices.Clone(x.Receipts)
					p := &x.Receipts[0]
					switch tc {
					case "backup":
						x.Pin = rec.Digest(nil)
					case "key":
						p.Sent.Key = "changed"
					case "digest":
						p.Sent.Digest = strings.Repeat("a", 64)
					case "target":
						p.Sent.Target = "different"
					case "attempt":
						p.Sent.Number++
					case "negative":
						p.Applied = false
					case "reference":
						p.Reference = ""
					case "duplicate":
						x.Receipts[1] = x.Receipts[0]
					case "partial":
						x.Receipts = x.Receipts[:1]
					}
					write(x)
					if tc == "pin" {
						dst.EvidencePin = rec.Digest(nil)
					}
					refuse(t, "restore", dst)
					missing(t, dst.Root)
				})
			}
			write(export)
			result := mustRecovery(t, "restore", dst)
			checkPublished(t, dst, result)
			noProof := dst
			noProof.Evidence, noProof.EvidencePin = "", ""
			refuse(t, "check-restore", noProof)
			if result.Pending != 0 || result.Active != 0 || result.Settled != 2 || result.TaskEffects != 0 || result.EvidencePin != dst.EvidencePin {
				t.Fatal("incorrect settlement")
			}
			o, stop := start(t, dst.Root, readConfig(t, dst.Root))
			for _, p := range export.Receipts {
				o.reject("task.get", args{"task_id": p.Sent.ID}, "UNSUPPORTED_VERSION")
				if e = o.h.primary.Read(ctx, func(c context.Context, tx storage.Tx) error {
					var receipt, key, outcome, state string
					if e := tx.QueryRow(c, `SELECT r.evidence,s.idempotency_key,a.outcome,t.state FROM task_reconciliations r
                    JOIN tasks t ON t.task_id=r.task_id AND t.app_id=r.app_id
                    JOIN task_steps s ON s.task_id=r.task_id AND s.app_id=r.app_id
                    JOIN task_attempts a ON a.task_id=t.task_id AND a.app_id=r.app_id AND a.attempt=r.attempt
                    WHERE r.task_id=?`, p.Sent.ID).Scan(&receipt, &key, &outcome, &state); e != nil {
						return e
					}
					if receipt != p.Reference || key != p.Sent.Key || outcome != "unknown" || state != "succeeded" {
						return errors.New("evidence lost")
					}
					return nil
				}); e != nil {
					t.Fatal(e)
				}
			}
			if a, e := foreignQueue(o.h).Claim(ctx); e != nil || a != nil {
				t.Fatal("duplicate dispatch", e)
			}
			if len(o.call("task.list", args{})["tasks"].([]any)) != 0 {
				t.Fatal("foreign body disclosed")
			}
			o.call("task.grant", args{"expected_revision": "2", "expires_at_ms": "9999999999999"})
			o.wait("task.get", o.call("task.submit", args{"idempotency_key": "local"}), "state", "succeeded")
			if len(o.call("task.list", args{})["tasks"].([]any)) != 1 {
				t.Fatal("local history lost")
			}
			stop()
			again := backupRequest(t, dst.Root)
			after := mustRecovery(t, "backup", again)
			if after.Pending != 0 || after.TaskEffects != 1 || after.Tasks != 3 {
				t.Fatal("cannot take second cut")
			}
		})
	}
}
