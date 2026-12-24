//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"path/filepath"

	"fons.dev/fons/internal/jsonwire"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/modules/tasks"
	"fons.dev/fons/internal/plugin/artifact"
	rec "fons.dev/fons/internal/recovery"
)

// This is an independent operator export from the target's durable records.
// A pin authenticates the selected bytes, not the truth of an assertion by
// the operator. Neither bundle data nor an application URI can supply it.
type receiptExport struct {
	Version  string             `json:"schema_version"`
	Pin      string             `json:"manifest_digest"`
	Receipts []confirmedReceipt `json:"receipts"`
}

type confirmedReceipt struct {
	Sent      tasks.Sent `json:"request"`
	Applied   bool       `json:"applied"`
	Reference string     `json:"reference"`
}

func (j *recoveryJob) checkEvidence() ([]confirmedReceipt, error) {
	expected := j.inventory.State.Pending
	if len(expected) == 0 {
		if j.Evidence != "" {
			return nil, invalid("unexpected-evidence")
		}
		return nil, nil
	}
	if j.Evidence == "" {
		return nil, rec.Invalid("pending-external")
	}
	dir := filepath.Dir(j.Evidence)
	if artifact.CheckRoot(dir) != nil {
		return nil, rec.Invalid("evidence")
	}
	data, e := artifact.OfflineFile(dir, filepath.Base(j.Evidence), 4<<20)
	var out receiptExport
	if e != nil || rec.Digest(data) != j.EvidencePin || jsonwire.StrictDecode(data, &out) != nil ||
		out.Version != "effect-receipts/v1" || out.Pin != j.Pin || len(out.Receipts) != len(expected) {
		return nil, rec.Invalid("evidence")
	}
	for k, p := range out.Receipts {
		if !p.Applied || !ex.Names(p.Reference) || p.Sent != expected[k] {
			return nil, rec.Invalid("evidence-mismatch")
		}
	}
	return out.Receipts, nil
}
