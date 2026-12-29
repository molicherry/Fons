//go:build fons_wasm && (linux || windows)

package plugin_test

import (
	"errors"
	"testing"
	"time"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
)

func TestRollbackRevalidatesCurrentAuthorityAndFencesOldPlans(t *testing.T) {
	f := setup(t)
	// This barrier deliberately parks a command through an entire cold
	// compilation under -race. Keep the real Host and budget tests at 3s.
	if err := f.manager.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.startWithDeadline(f.repo, 2*time.Minute)
	first := build(t, "lookup")
	next := build(t, "prefix", "--id", lookup)
	f.apply(first, "")
	f.apply(next, "")
	f.apply(grant("1", "A"), "")
	f.apply(object{"action": "activate", "plugin_id": lookup, "release": first["release"], "expected_revision": "1"}, "")
	f.apply(bind("1", lookup), "")
	upgrade := object{"action": "upgrade", "plugin_id": lookup, "from_release": first["release"], "release": next["release"], "expected_revision": "2", "operation_id": "v2"}
	f.apply(upgrade, "")
	f.apply(configure("1", "A"), "")
	f.apply(grant("2"), "")
	reverse := func() object {
		return object{"action": "rollback", "plugin_id": lookup, "from_release": next["release"], "release": first["release"], "expected_revision": "3", "upgrade_operation_id": "v2"}
	}
	f.apply(reverse(), "FORBIDDEN")
	state, err := f.repo.Registry(t.Context(), nil)
	if err != nil || len(state.Plugins[lookup].Grants) != 0 || state.Plugins[lookup].Release != next["release"] || state.Plugins[lookup].Revision != 3 {
		t.Fatalf("rollback revived a grant or switched a release: %+v %v", state, err)
	}
	f.apply(grant("3", "A"), "")
	resume := f.pause("after-plan", f.id(), "A")
	f.apply(reverse(), "")
	if err = resume(); fault.Public(err).Code != "STALE_PLAN" {
		t.Fatalf("expected STALE_PLAN after rollback, got %v", err)
	}
	f.assertFacts(0, 0)
	state, err = f.repo.Registry(t.Context(), nil)
	p := state.Plugins[lookup]
	if err != nil || p.Revision != 4 || p.GrantRevision != 4 || p.ConfigRevision != 2 || p.Release != first["release"] || state.Binding.Revision != 2 {
		t.Fatalf("rollback replaced independent revisions: %+v %v", state, err)
	}
}

func TestReleaseSwitchLostAckRecoversExactLedgerTarget(t *testing.T) {
	f := setup(t)
	old := build(t, "trim")
	next := build(t, "lower", "--id", "example.trim")
	f.apply(old, "")
	f.apply(next, "")
	f.apply(object{"action": "activate", "plugin_id": old["plugin_id"], "release": old["release"], "expected_revision": "1"}, "")
	for _, change := range []object{
		{"action": "upgrade", "plugin_id": old["plugin_id"], "from_release": old["release"], "release": next["release"], "expected_revision": "2", "operation_id": "up"},
		{"action": "rollback", "plugin_id": old["plugin_id"], "from_release": next["release"], "release": old["release"], "expected_revision": "3", "upgrade_operation_id": "up", "operation_id": "back"},
	} {
		if err := f.manager.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
		f.start(lostAck{f.repo})
		_, err := f.manager.Apply(t.Context(), marshal(change))
		if !errors.Is(err, storage.ErrCommitUnknown) || f.manager.Ready() {
			t.Fatalf("unconfirmed switch: %v", err)
		}
		if err = f.manager.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
		f.start(f.repo)
		op := f.apply(change, "")
		state, err := f.repo.Registry(t.Context(), nil)
		p := state.Plugins["example.trim"]
		if err != nil || op.Step != "reconciled-current-view" || p.Release != change["release"] || p.Revision != op.ExpectedRevision+1 {
			t.Fatalf("selection %+v operation %+v %v", p, op, err)
		}
	}
}
