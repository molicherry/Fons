//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"context"
	"encoding/json"
	"os"
	"slices"

	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/plugin/artifact"
	rec "fons.dev/fons/internal/recovery"
	"fons.dev/fons/internal/storage/redis"
)

// Read only after reconnecting to every committed SQL target. Reuse the
// bounded snapshot readers and keep one database image in memory at a time.
func (j *recoveryJob) targetDigests(ctx context.Context) ([]string, error) {
	digests := make([]string, 0, len(j.slots))
	for _, slot := range j.slots {
		data, err := slot.StableSnapshot(ctx)
		if err != nil {
			return nil, err
		}
		digests = append(digests, rec.Digest(data))
	}
	return digests, nil
}

func (j *recoveryJob) confirmTargets(ctx context.Context, next rec.Owner, run, facts string) error {
	for _, s := range j.slots {
		if err := s.Check(ctx); err != nil {
			return err
		}
	}
	x := j.inventory.State
	if err := x.webFiles(ctx, j.Root, "", true); err != nil {
		return err
	}
	if f := x.Facts; f != nil {
		image, e := redis.CaptureFacts(ctx, os.Getenv("FONS_FACTS"), next.For(x.Config.App, x.Config.StorageID), f.Storage)
		// A restart after publication is safe only if persistence reproduced
		// every field. During publication the reserved process must not change.
		if e != nil || rec.Ownership(image.Owner) != next || run != "" && image.Run != run || image.Service != f.Service || image.Objects != f.Objects || image.Receipts != f.Receipts || rec.Digest(image.Data) != facts {
			return rec.Invalid("restored-facts")
		}
	} else if facts != "" {
		return rec.Invalid("restored-facts")
	}
	return ctx.Err()
}

func (j *recoveryJob) checkFiles(published bool) error {
	v := j.inventory.State.Config
	names := []string{"workspace.db.lock", "recovery.intent", "recovery.json", rec.PublicationName}
	if published {
		names = append(names, "workspace.json")
	}
	if v.Driver == "sqlite" {
		names = append(names, "workspace.db")
	}
	if v.RuntimePin != "" {
		names = append(names, "web")
	}
	return artifact.CheckSet(j.Root, names)
}

func (j *recoveryJob) publication() (rec.Publication, []byte, error) {
	proof, err := j.bundle.ReadPublication(j.Root)
	if err != nil || proof.Manifest != j.Pin {
		return rec.Publication{}, nil, rec.Invalid("publication")
	}
	intent, err := artifact.OfflineFile(j.Root, "recovery.intent", 128)
	if err != nil || string(intent) != j.Pin+"\n" {
		return rec.Publication{}, nil, rec.Invalid("publication")
	}
	body, err := artifact.OfflineFile(j.Root, "recovery.json", rec.MaxMetadata)
	if err != nil || rec.Digest(body) != proof.Report {
		return rec.Publication{}, nil, rec.Invalid("publication")
	}
	return proof, body, nil
}

// Reconcile a lost restore reply on the unused, isolated target. Never run
// migrations, commit new ownership, replay effects or repair a partial copy.
func (j *recoveryJob) checkRestore(ctx context.Context, action string) (RecoveryReport, error) {
	var zero RecoveryReport
	v := j.inventory.State.Config
	if j.checkFiles(true) != nil {
		return zero, rec.Invalid("publication")
	}
	guard, err := local.Acquire(Location(j.Root))
	if err != nil {
		return zero, err
	}
	defer guard.Close()

	proof, body, err := j.publication()
	var report RecoveryReport
	if err != nil || jsonwire.StrictDecode(body, &report) != nil ||
		report.Action != action || report.Pin != j.Pin || report.Backup != j.inventory.ID || report.Operation != j.Operation ||
		report.EvidencePin != j.EvidencePin || report.Restored == nil || !validOwner(*report.Restored) || report.Restored.Term != 1 ||
		(report.Purged != nil) != (action == "purge-copy") {
		return zero, rec.Invalid("publication")
	}
	next := *report.Restored
	v.RecoveryLineage = next.Lineage
	boot, err := artifact.OfflineFile(j.Root, "workspace.json", rec.MaxMetadata)
	if err != nil || rec.Digest(boot) != proof.Bootstrap {
		return zero, rec.Invalid("publication")
	}
	expected, err := json.MarshalIndent(v, "", "  ")
	if err != nil || rec.Digest(append(expected, '\n')) != proof.Bootstrap {
		return zero, rec.Invalid("publication")
	}
	if _, err = j.checkEvidence(); err != nil {
		return zero, err
	}
	defer j.closeSlots()
	if err = j.readBack(ctx, v, next, report.Purged); err != nil {
		return zero, err
	}
	actual, err := j.targetDigests(ctx)
	if err != nil {
		return zero, err
	}
	if !slices.Equal(actual, proof.Databases) {
		return zero, rec.Invalid("restored-content")
	}
	if err = j.confirmTargets(ctx, next, "", proof.Facts); err != nil {
		return zero, err
	}
	return report, nil
}
