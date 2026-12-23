//go:build fons_wasm

package headless

import (
	"encoding/json"
	"strings"
	"testing"

	"fons.dev/fons/internal/plugin/wasm"
)

func TestProcessorPlanCanOnlyConfirmTheOwnersTargetAndResult(t *testing.T) {
	spec := ProcessorSpec()
	snapshot := json.RawMessage(`{"record_id":"A","revision":"9007199254740993"}`)
	result := textInput("中")
	validate := func(raw string) error {
		return spec.Validate(snapshot, result, &wasm.Plan{Contract: spec.Profile.Plan, Value: json.RawMessage(raw)})
	}
	valid := `{"record_id":"A","expected_revision":"9007199254740993","text":"中"}`
	if err := validate(valid); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		strings.Replace(valid, `"A"`, `"B"`, 1),
		strings.Replace(valid, "993", "992", 1),
		strings.Replace(valid, "中", "unrelated", 1),
		strings.Replace(valid, `"中"`, "null", 1),
		strings.Replace(valid, "}", `,"owner":"other"}`, 1),
		strings.Replace(valid, "}", `,"record_id":"A"}`, 1),
	} {
		if err := validate(raw); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	if err := spec.Validate(snapshot, textInput(strings.Repeat("中", 342)), nil); err == nil {
		t.Fatal("output exceeded byte budget")
	}
}
