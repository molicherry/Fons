//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"context"
	"strconv"
	"time"

	"fons.dev/fons/examples/headless"
	rec "fons.dev/fons/internal/recovery"
)

// A purge is a transformation of a validated, unpublished copy. It has
// no operation on an existing database or arbitrary owner-controlled SQL.
type purgeResult struct {
	Owner     string `json:"owner_id"`
	Storage   string `json:"storage_identity"`
	Removed   int64  `json:"removed,string"`
	Revisions int64  `json:"removed_revisions,string"`
}

func (j *recoveryJob) checkPurge() error {
	x := j.inventory.State
	v := x.Config
	if j.PurgeOwner != headless.ModuleID || j.PurgeStorage != v.StorageID || len(x.Databases) != 1 ||
		v.Sources || v.RuntimePin != "" || v.Cache || v.Facts || v.Events || x.Active != 0 || len(x.Pending) != 0 {
		return rec.Invalid("purge-scope")
	}
	d := x.Databases[0]
	if d.Records <= 0 || j.PurgeCount != strconv.FormatInt(d.Records, 10) || d.Receipts != 0 || len(d.Windows) != 0 ||
		d.Cutoff <= 0 || d.Cutoff > time.Now().UnixMilli() {
		return rec.Invalid("purge-retention")
	}
	return nil
}

func (j *recoveryJob) purgeStaged(ctx context.Context, staged applicationState) (*purgeResult, error) {
	// inspect already verified the exact schema, control inventory, owner,
	// receipt floor and counter task specifications on this connection.
	q := j.slots[0].Conn
	if e := checkTrue(ctx, q, "purge-dependency", `SELECT NOT EXISTS(SELECT 1 FROM runtime_operations)
		AND NOT EXISTS(SELECT 1 FROM fons_command_receipts)`); e != nil {
		return nil, e
	}
	if staged.Config.Tasks {
		if e := checkTrue(ctx, q, "purge-task", `SELECT NOT EXISTS(SELECT 1 FROM task_schedules)
			AND NOT EXISTS(SELECT 1 FROM task_steps)
			AND NOT EXISTS(SELECT 1 FROM tasks WHERE owner_id<>$1 OR recovery_policy<>'idempotent_retry'
				OR state<>'succeeded' OR completed_at IS NULL)`, counterOwner); e != nil {
			return nil, e
		}
	}
	affected, err := q.ExecContext(ctx, `DELETE FROM example_transform_records WHERE app_id=$1`, staged.Config.App)
	if err != nil {
		return nil, err
	}
	d := staged.Databases[0]
	n, err := affected.RowsAffected()
	if err != nil || n != d.Records {
		return nil, rec.Invalid("purge-count")
	}
	return &purgeResult{Owner: headless.ModuleID, Storage: d.Ref.Storage, Removed: n, Revisions: d.Revisions}, nil
}
