//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/local"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/modules/tasks"
	"fons.dev/fons/internal/plugin/artifact"
	rec "fons.dev/fons/internal/recovery"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/redis"
)

func (j *recoveryJob) restore(ctx context.Context, action string) (_ RecoveryReport, failure error) {
	var zero RecoveryReport
	x := j.inventory.State
	v := x.Config
	old := j.manifest.Owner.For(v.App, v.StorageID)
	if err := j.point(ctx, "verified"); err != nil {
		return zero, err
	}

	proof, err := j.checkEvidence()
	if err != nil {
		return zero, err
	}
	var run string
	var factDigest [32]byte
	if x.Facts != nil {
		run, err = redis.EmptyFacts(ctx, os.Getenv("FONS_FACTS"), x.Facts.Service)
		if err != nil {
			return zero, err
		}
	}
	if err = artifact.NewPrivateSet(j.Root); err != nil {
		return zero, err
	}
	guard, err := j.acquire()
	if err != nil {
		return zero, err
	}
	defer guard.Close()
	if err = artifact.CheckSet(j.Root, []string{"workspace.db.lock"}); err != nil {
		return zero, err
	}
	if err = local.PublishFile(filepath.Join(j.Root, "recovery.intent"), []byte(j.Pin+"\n"), 0600); err != nil {
		return zero, err
	}
	if err = x.webFiles(ctx, j.Bundle, j.Root, true); err != nil {
		return zero, err
	}
	if err = j.point(ctx, "artifacts"); err != nil {
		return zero, err
	}
	defer j.closeSlots(&failure)
	for k, d := range x.Databases {
		data, e := j.bundle.Load(snapshotName(d.Ref.Storage), j.inventory.Snapshots[k], storage.MaxSnapshot)
		if e != nil {
			return zero, e
		}
		if _, e = j.reserve(ctx, d.Ref, v, data, 0); e != nil {
			return zero, e
		}
		if e = j.point(ctx, "stage/"+d.Ref.ID); e != nil {
			return zero, e
		}
	}
	staged, err := j.inspect(ctx, v)
	if err != nil {
		return zero, err
	}
	if x.Facts != nil {
		if staged.Facts == nil || staged.Facts.Storage != x.Facts.Storage {
			return zero, rec.Invalid("facts-storage")
		}
		// Redis is independently authenticated and restored below. Only the
		// fact ID and initialization flag are authoritative in the SQL copy.
		staged.Facts = x.Facts
	}
	if !reflect.DeepEqual(staged, x) {
		return zero, rec.Invalid("staged-state")
	}
	var purged *purgeResult
	if action == "purge-copy" {
		if purged, err = j.purgeStaged(ctx, staged); err != nil {
			return zero, err
		}
	}
	next := rec.Owner{Lineage: core.Identity(), Term: 1, Epoch: core.Identity()}
	if err = j.rotate(ctx, x, next); err != nil {
		return zero, err
	}
	for _, p := range proof {
		if err = tasks.ConfirmSent(ctx, j.slots[0].Conn, v.App, p.Sent, p.Reference, time.Now().UnixMilli()); err != nil {
			return zero, err
		}
	}
	if err = j.point(ctx, "rotated"); err != nil {
		return zero, err
	}

	// Additional targets commit before the control store. A failure cannot
	// be compensated safely with DROP, overwrites or replay in place.
	for k := len(j.slots) - 1; k >= 0; k-- {
		if err = j.slots[k].Commit(ctx); err != nil {
			return zero, err
		}
		if err = j.point(ctx, "commit/"+x.Databases[k].Ref.ID); err != nil {
			return zero, err
		}
	}
	if x.Facts != nil {
		data, e := j.bundle.Load(snapshotName(x.Facts.Storage), j.inventory.Snapshots[len(x.Databases)], storage.MaxSnapshot)
		if e != nil {
			return zero, e
		}
		if factDigest, e = redis.RestoreFacts(ctx, os.Getenv("FONS_FACTS"), run, x.Facts.Storage, old, next.For(v.App, v.StorageID), data); e != nil {
			return zero, e
		}
		if e = j.point(ctx, "facts"); e != nil {
			return zero, e
		}
	}
	v.RecoveryLineage = next.Lineage
	if err = j.readBack(ctx, v, next, purged); err != nil {
		return zero, err
	}
	report := j.report(action)
	report.Purged = purged
	report.Restored = &next
	report.Active -= int64(len(proof))
	report.Settled = len(proof)
	report.Pending = 0
	report.EvidencePin = j.EvidencePin
	report.RenewGrant = v.Tasks
	report.Takeover = v.Facts
	body, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return zero, err
	}
	body = append(body, '\n')
	if err = local.PublishFile(filepath.Join(j.Root, "recovery.json"), body, 0600); err != nil {
		return zero, err
	}
	config, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return zero, err
	}
	config = append(config, '\n')
	stamp := rec.Publication{Manifest: j.Pin, Report: rec.Digest(body), Bootstrap: rec.Digest(config)}
	if stamp.Databases, err = j.targetDigests(ctx); err != nil {
		return zero, err
	}
	if x.Facts != nil {
		stamp.Facts = fmt.Sprintf("sha256:%x", factDigest)
	}
	if err = j.bundle.SealPublication(j.Root, stamp); err != nil {
		return zero, err
	}
	if err = j.point(ctx, "before-bootstrap"); err != nil {
		return zero, err
	}
	read, _, err := j.publication()
	if err != nil || !reflect.DeepEqual(read, stamp) || j.checkFiles(false) != nil {
		return zero, rec.Invalid("publication")
	}
	if err = j.confirmTargets(ctx, next, run, stamp.Facts); err != nil {
		return zero, err
	}
	if err = local.PublishFile(filepath.Join(j.Root, "workspace.json"), config, 0600); err != nil {
		return zero, errors.Join(storage.ErrCommitUnknown, err)
	}
	if err = j.point(ctx, "bootstrap-published"); err != nil {
		return zero, errors.Join(storage.ErrCommitUnknown, err)
	}
	return report, nil
}

// Reopen on new physical connections. Never infer that every service has
// committed simply because the primary returned success.
func (j *recoveryJob) readBack(c context.Context, v Config, next rec.Owner, purged *purgeResult) error {
	previous := j.slots
	j.closeSlots(nil)
	expected := j.inventory.State
	for k, d := range expected.Databases {
		var pid int32
		// A separate check-restore has no previous sessions to wait for.
		if len(previous) == len(expected.Databases) {
			pid = previous[k].BackendPID
		}
		if _, e := j.reserve(c, d.Ref, v, nil, pid); e != nil {
			return e
		}
	}
	actual, e := j.inspect(c, v)
	if e != nil {
		return e
	}
	if len(actual.Databases) != len(expected.Databases) {
		return rec.Invalid("restored-sources")
	}
	for k, d := range actual.Databases {
		prior := expected.Databases[k]
		if d.Owner != next || d.Window == prior.Window || slices.Contains(prior.Windows, d.Window) {
			return rec.Invalid("restored-owner")
		}
		actual.Databases[k].Owner = prior.Owner
		actual.Databases[k].Window = prior.Window
	}
	actual.Config.RecoveryLineage = expected.Config.RecoveryLineage
	if v.Tasks {
		if e = checkTrue(c, j.slots[0].Conn, "grant", `SELECT expires_at=0 FROM example_counter_grant WHERE slot=1`); e != nil {
			return e
		}
	}
	if f := actual.Facts; f != nil {
		if expected.Facts == nil || f.Storage != expected.Facts.Storage {
			return rec.Invalid("facts-storage")
		}
		// The dedicated Redis readback is last, just before publication.
		actual.Facts = expected.Facts
	}
	if purged != nil {
		expected.Databases = slices.Clone(expected.Databases)
		expected.Databases[0].Records = 0
		expected.Databases[0].Revisions = 0
	}
	expected.Active -= int64(len(expected.Pending))
	expected.Pending = nil
	if !reflect.DeepEqual(actual, expected) {
		return rec.Invalid("readback")
	}
	return nil
}

func (j *recoveryJob) rotate(c context.Context, x applicationState, next rec.Owner) error {
	app := x.Config.App
	primary := j.slots[0].Conn
	now := time.Now().UnixMilli()
	// Every staged dataset is isolated, its original ownership and full
	// migration inventory validated, and its write reservation still held.
	for k, d := range x.Databases {
		table := "source_ownership"
		if k == 0 {
			table = "fons_ownership"
		}
		q := j.slots[k].Conn
		if err := ex.Changed(q.ExecContext(c, "UPDATE "+table+` SET owner_lineage=$1,owner_term=1,host_epoch=$2,changed_at=$3
            WHERE slot=1 AND app_id=$4 AND storage_identity=$5 AND owner_lineage=$6 AND owner_term=$7 AND host_epoch=$8`,
			next.Lineage, next.Epoch, now, app, d.Ref.Storage, d.Owner.Lineage, d.Owner.Term, d.Owner.Epoch)); err != nil {
			return err
		}
	}
	if x.Config.RecoveryLineage == "" {
		if err := installHistory(c, primary, app, next.Epoch, now); err != nil {
			return err
		}
	} else {
		// Rebuild from all surviving receipts, including older branches.
		if _, e := primary.ExecContext(c, "DELETE FROM workspace_window_history WHERE app_id=$1", app); e != nil {
			return e
		}
	}
	for k, d := range x.Databases {
		window := core.Identity()
		for _, w := range d.Windows {
			if err := ex.Changed(primary.ExecContext(c, `INSERT INTO workspace_window_history(app_id,command_id,window_epoch,storage_identity) VALUES($1,$2,$3,$4)`, app, headless.CommandID, w, d.Ref.Storage)); err != nil {
				return err
			}
		}
		if err := ex.Changed(primary.ExecContext(c, `UPDATE workspace_window_routes SET window_epoch=$1 WHERE app_id=$2 AND command_id=$3 AND storage_identity=$4 AND window_epoch=$5`, window, app, headless.CommandID, d.Ref.Storage, d.Window)); err != nil {
			return err
		}
		if err := ex.Changed(j.slots[k].Conn.ExecContext(c, `UPDATE fons_idempotency_windows SET window_epoch=$1 WHERE app_id=$2 AND command_id=$3 AND window_epoch=$4`, window, app, headless.CommandID, d.Window)); err != nil {
			return err
		}
	}
	oldObservations := []string{"module_observations"}
	if x.Config.Sources {
		oldObservations = append(oldObservations, "data_source_observations")
	}
	if x.Config.RuntimePin != "" {
		oldObservations = append(oldObservations, "plugin_observations")
	}
	for _, t := range oldObservations {
		if _, e := primary.ExecContext(c, "DELETE FROM "+t+" WHERE app_id=$1", app); e != nil {
			return e
		}
	}
	if x.Config.Tasks {
		if err := ex.Changed(primary.ExecContext(c, `UPDATE example_counter_grant SET expires_at=0,revision=revision+1 WHERE slot=1 AND revision<9223372036854775807`)); err != nil {
			return err
		}
	}
	v := x.Config
	v.RecoveryLineage = next.Lineage
	return checkLedger(c, primary, app, primaryRef(v), (&Host{config: v}).primaryMigrations())
}

func installHistory(c context.Context, db *sql.Conn, app, epoch string, now int64) error {
	step := historyMigration()
	if _, err := db.ExecContext(c, step.SQL); err != nil {
		return err
	}
	return ex.Changed(db.ExecContext(c, `INSERT INTO schema_migrations(app_id,source_id,owner,migration_id,checksum,state,host_epoch,started_at,finished_at)
      VALUES($1,'primary',$2,$3,$4,'applied',$5,$6,$6)`, app, step.Owner, step.ID, rec.Digest([]byte(step.SQL))[7:], epoch, now))
}
