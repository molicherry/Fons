//go:build fons_wasm

package headless

import (
	"context"
	_ "embed"
	"encoding/json"
	"strconv"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/plugin"
	"fons.dev/fons/internal/plugin/artifact"
	"fons.dev/fons/internal/plugin/wasm"
)

//go:embed contracts/text.schema.json
var textSchema []byte

//go:embed contracts/config.schema.json
var configSchema []byte

type textValue struct {
	Text *string `json:"text"`
}
type snapshot struct {
	RecordID string `json:"record_id"`
	Revision string `json:"revision"`
}

func textInput(text string) json.RawMessage {
	raw, _ := json.Marshal(textValue{Text: &text})
	return raw
}
func decodeText(raw json.RawMessage) (string, error) {
	var v textValue
	if jsonwire.StrictDecode(raw, &v) != nil || v.Text == nil || len(*v.Text) > 1024 {
		return "", fault.New("INVALID_ARGUMENT", "example.processor-text")
	}
	return *v.Text, nil
}

// The example supplies the contract, scope resolution, and final mutation
// rules. The scheduler cannot choose a record, revision or repository.
func ProcessorSpec() plugin.Spec {
	return plugin.Spec{
		Profile: artifact.Profile{
			Builtin: ProviderID, Extension: wasm.Contract{ID: ExtensionID, Version: ContractVersion},
			Query: wasm.Contract{ID: QueryID, Version: ContractVersion}, Plan: "example.transform-plan/v1",
			TextSchema: textSchema, ConfigSchema: configSchema,
		},
		Builtin: func(raw json.RawMessage) (json.RawMessage, error) {
			text, err := decodeText(raw)
			if err != nil {
				return nil, err
			}
			return textInput(normalize(text)), nil
		},
		Validate: func(raw, result json.RawMessage, p *wasm.Plan) error {
			text, err := decodeText(result)
			if err != nil || p == nil {
				return err
			}
			var s snapshot
			var mutation struct {
				RecordID string  `json:"record_id"`
				Expected string  `json:"expected_revision"`
				Text     *string `json:"text"`
			}
			if jsonwire.StrictDecode(raw, &s) != nil || jsonwire.StrictDecode(p.Value, &mutation) != nil ||
				mutation.RecordID != s.RecordID || mutation.Expected != s.Revision || mutation.Text == nil || *mutation.Text != text {
				return fault.New("INVALID_ARGUMENT", "example.processor-plan")
			}
			return nil
		},
		ValidateConfig: func(raw json.RawMessage) error {
			var config struct {
				Value string `json:"value"`
			}
			if jsonwire.StrictDecode(raw, &config) != nil || len(config.Value) > 255 {
				return fault.New("INVALID_ARGUMENT", "example.processor-config")
			}
			return nil
		},
		ValidateGrant: func(g control.Grant) error {
			if _, ok := grantRecords(g); !ok {
				return fault.New("INVALID_ARGUMENT", "example.scope-policy")
			}
			return nil
		},
		Allows: func(g control.Grant, command, query json.RawMessage) bool {
			var a, b target
			if jsonwire.StrictDecode(command, &a) != nil || jsonwire.StrictDecode(query, &b) != nil || !validID(b.RecordID) {
				return false
			}
			ids, ok := grantRecords(g)
			if !ok {
				return false
			}
			if g.Policy == "target" {
				return a.RecordID == b.RecordID
			}
			return ids[b.RecordID]
		},
	}
}

func grantRecords(g control.Grant) (map[string]bool, bool) {
	if g.Policy == "target" {
		return nil, jsonwire.StrictDecode(g.Params, &struct{}{}) == nil
	}
	var params struct {
		IDs []string `json:"record_ids"`
	}
	if g.Policy != "records" || jsonwire.StrictDecode(g.Params, &params) != nil || len(params.IDs) == 0 || len(params.IDs) > 32 {
		return nil, false
	}
	ids := map[string]bool{}
	for _, id := range params.IDs {
		if !validID(id) || ids[id] {
			return nil, false
		}
		ids[id] = true
	}
	return ids, true
}

func ProcessorPlanner(m *plugin.Manager) core.Planner {
	return func(ctx context.Context, v control.View, reads core.ReadServices, in core.Input) (any, core.PlanCheck, error) {
		p, err := readPlan(ctx, reads, in)
		if err != nil {
			return nil, nil, err
		}
		// Never disclose the stored text without a separately authorized query.
		projected, _ := json.Marshal(snapshot{p.recordID, strconv.FormatInt(p.expected, 10)})
		result, check, err := m.Process(ctx, v, reads, in.Target, textInput(p.text), projected)
		if err != nil {
			return nil, nil, err
		}
		p.text, err = decodeText(result)
		return p, check, err
	}
}
