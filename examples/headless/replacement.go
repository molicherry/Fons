//go:build fons_web || fons_data

package headless

import (
	"context"
	"encoding/json"

	"fons.dev/fons/internal/core"
)

// Replacement is the workspace's built-in whole-record replacement. Its
// output depends only on validated input. Absence and expected revision
// are enforced by the INSERT or UPDATE in RecordWriter.Put. Processors
// and commands deriving output from existing rows still need readPlan.
type Replacement struct{ Command }

func (*Replacement) Plan(ctx context.Context, _ core.ReadServices, in core.Input) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var parsed input
	// Command.Validate produced these bytes with json.Marshal.
	if err := json.Unmarshal(in.Normalized, &parsed); err != nil {
		return nil, err
	}
	expected, err := revision(parsed.ExpectedRevision)
	if err != nil {
		return nil, err
	}
	return plan{recordID: parsed.RecordID, text: normalize(parsed.Text), expected: expected}, nil
}
