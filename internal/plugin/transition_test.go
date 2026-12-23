//go:build fons_wasm && (linux || windows)

package plugin_test

import (
	"context"
	"errors"
	"testing"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
)

type interruptedPublication struct {
	control.ProcessorRepository
	step string
}

func (r interruptedPublication) ObservePlugins(ctx context.Context, state control.Registry, observed map[string]control.PluginObservation) error {
	if r.step == "observe" && len(state.Plugins) != 0 {
		return errors.New("test interrupted observation")
	}
	return r.ProcessorRepository.ObservePlugins(ctx, state, observed)
}
func (r interruptedPublication) FinishOperation(ctx context.Context, id, state, step, code string) (control.Operation, error) {
	if r.step == "finish" {
		return control.Operation{}, errors.New("test interrupted operation finalization")
	}
	return r.ProcessorRepository.FinishOperation(ctx, id, state, step, code)
}

func TestInterruptedPublicationNeverReopensAdmission(t *testing.T) {
	request := build(t, "trim")
	for _, step := range []string{"observe", "finish"} {
		t.Run(step, func(t *testing.T) {
			f := setup(t)
			if err := f.manager.Close(t.Context()); err != nil {
				t.Fatal(err)
			}
			f.start(interruptedPublication{f.repo, step})
			op, err := f.manager.Apply(t.Context(), marshal(request))
			if !errors.Is(err, storage.ErrCommitUnknown) || op.Effective || f.manager.Ready() {
				t.Fatalf("unexpected outcome: %+v %v", op, err)
			}
			id := request["operation_id"].(string)
			op, err = f.repo.Operation(t.Context(), id)
			if err != nil || op.Step != "desired-committed" || op.Effective {
				t.Fatalf("lost control evidence: %+v %v", op, err)
			}
			if _, err := f.invoke("all", f.id(), "A", "0", "new"); fault.Public(err).Code != "OWNERSHIP_LOST" {
				t.Fatal(err)
			}
			f.assertFacts(0, 0)
			if err := f.manager.Close(t.Context()); err != nil {
				t.Fatal(err)
			}
			f.start(f.repo)
			f.apply(request, "")
			before, err := f.repo.Registry(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			f.apply(object{"action": "disable", "plugin_id": "example.trim", "expected_revision": "1"}, "")
			err = f.repo.ObservePlugins(t.Context(), before, map[string]control.PluginObservation{
				"example.trim": {State: "stopped", Generation: "stale"},
			})
			if fault.Public(err).Code != "CONFLICT" {
				t.Fatalf("stale observation: %v", err)
			}
		})
	}
}
