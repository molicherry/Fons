//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package f3_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"fons.dev/fons/internal/core"
)

const originalKey, updatedKey = "test.v1", "test.v2"

// Disposable test custody outside the Host, backups and reports.
// Only the offline program receives the selected version.
type keyCustody struct {
	t         *testing.T
	dir, tool string
	refused   []string
}

func newCustody(t *testing.T, tool string) *keyCustody {
	k := &keyCustody{t: t, dir: t.TempDir(), tool: tool}
	for _, id := range []string{originalKey, updatedKey} {
		must(t, os.WriteFile(filepath.Join(k.dir, id), []byte(core.Identity()+core.Identity()), 0600))
	}
	return k
}

func (k *keyCustody) load(id string) string {
	if id != originalKey && id != updatedKey {
		k.t.Fatal("unknown test key")
	}
	return string(read(k.t, filepath.Join(k.dir, id)))
}

func (k *keyCustody) verify(id, key, bundle, pin, exe, want string) {
	k.t.Helper()
	r := run(k.t, k.tool, key, want == "", nil, "verify", "-bundle", bundle, "-key-id", id, "-pin", pin, "-host", exe)
	if want != "" {
		if r["code"] != "NOT_READY" || r["reason"] != "recovery."+want {
			k.t.Fatal("unexpected offline refusal", r["reason"])
		}
		k.refused = append(k.refused, want)
	}
}

func (k *keyCustody) reopen(pg, redis bool, current, next, nextPin string, first, second obj) obj {
	t, tool, rotated := k.t, k.tool, k.load(updatedKey)
	t.Helper()
	// Recover the second point on fresh services, with the old
	// publisher unavailable. Reconcile both generations of receipts.
	fresh(t, pg).bind(t)
	reopened := filepath.Join(t.TempDir(), "second")
	restoreNext := []string{"restore", "-root", reopened, "-bundle", next, "-pin", nextPin, "-host", current,
		"-key-id", updatedKey, "-operation", "recover.v2", "-writers-stopped"}
	if r := run(t, tool, k.load(originalKey), false, nil, restoreNext...); r["reason"] != "recovery.authentication" {
		t.Fatal("unexpected key refusal", r["reason"])
	}
	if _, err := os.Lstat(reopened); !os.IsNotExist(err) {
		t.Fatal("published with the previous key")
	}
	done := run(t, tool, rotated, true, nil, restoreNext...)
	if !reflect.DeepEqual(run(t, tool, rotated, true, nil, append([]string{"check-restore"}, restoreNext[1:]...)...), done) {
		t.Fatal("second recovery publication")
	}
	p := serve(t, current, reopened)
	p.assets()
	if r := p.call("record.get", obj{"record_id": "hello"}); r["revision"] != "2" || r["text"] != "CANARY" {
		t.Fatal("wrong recovery point")
	}
	for _, tc := range []struct {
		input obj
		want  string
	}{{first, "ORIGINAL"}, {second, "CANARY"}} {
		if p.call("record.result", obj{"operation_id": tc.input["operation_id"]})["value"].(obj)["text"] != tc.want {
			t.Fatal("receipt mismatch after key rotation")
		}
	}
	if e := p.call("execution.status", obj{}); e["event_effects"] != "2" || e["task_effects"] != "1" {
		t.Fatal("effect drift after rotation")
	}
	if redis {
		state := p.call("facts.inspect", obj{})
		if state["attached"] != false || p.call("facts.review", obj{"previous_writer": state["previous_writer"], "operation_id": "old"})["revision"] != "1" {
			t.Fatal("facts after key rotation")
		}
	}
	return obj{"versions": []string{originalKey, updatedKey}, "offline_refusals": k.refused, "old_key_restore_blocked": true,
		"matched_receipts": 2, "reopened_revision": 2, "stop_ms": p.stop()}
}
