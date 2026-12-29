//go:build fons_data

package tasks

import (
	"context"
	"regexp"
	"slices"

	"fons.dev/fons/internal/fault"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/storage"
)

// A page is one read snapshot. IDs are opaque. The cursor makes no
// chronological claims or guarantees about concurrent insertions.
type Summary struct {
	ID        string `json:"task_id"`
	State     string `json:"state"`
	Attempt   int64  `json:"attempt,string"`
	Created   int64  `json:"created_at_ms,string"`
	Completed int64  `json:"completed_at_ms,string,omitempty"`
	LastError string `json:"last_error_code,omitempty"`
	Local     bool   `json:"local"`
}

var taskID = regexp.MustCompile(`^[0-9a-f]{32}$`)

func (q Queue) List(ctx context.Context, after string) ([]Summary, error) {
	return q.list(ctx, after, false)
}

// ListLocal is the restricted operator view. Filter before LIMIT so that
// foreign histories cannot disclose their data or consume the page.
func (q Queue) ListLocal(ctx context.Context, after string) ([]Summary, error) {
	return q.list(ctx, after, true)
}

func (q Queue) list(ctx context.Context, after string, local bool) ([]Summary, error) {
	if after != "" && !taskID.MatchString(after) {
		return nil, fault.New("INVALID_ARGUMENT", "task.cursor")
	}
	page := make([]Summary, 0, ex.Batch)
	err := q.Source.Read(ctx, func(c context.Context, tx storage.Tx) error {
		stmt := "SELECT " + fields + " FROM tasks WHERE app_id=? AND task_id>?"
		if local {
			stmt += " AND recovery_policy='idempotent_retry'"
		}
		rs, err := tx.Query(c, stmt+" ORDER BY task_id LIMIT 64", q.Source.AppID(), after)
		if err != nil {
			return err
		}
		defer rs.Close()
		selected := make([]Task, 0, ex.Batch)
		for rs.Next() {
			t, e := scan(rs)
			if e != nil {
				return e
			}
			selected = append(selected, t)
		}
		if err := rs.Err(); err != nil {
			return err
		}
		if err := rs.Close(); err != nil {
			return err
		}
		for _, t := range selected {
			if err := q.authorize(c, tx, t.Spec, "inspect"); err != nil {
				return err
			}
			page = append(page, Summary{t.ID, t.State, t.Number, t.Created, t.Completed, t.LastError, t.Policy == Local})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return page, nil
}

// RetireLocal withdraws deduplication for exactly the requested keys. Never
// discard in-flight tasks, external evidence, or an unconfirmed firing.
// All retention checks use the Host clock, never a caller-supplied cutoff.
func (q Queue) RetireLocal(ctx context.Context, ids []string) error {
	if len(ids) == 0 || len(ids) > ex.Batch {
		return fault.New("INVALID_ARGUMENT", "task.retire-batch")
	}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	for n, id := range ids {
		if !taskID.MatchString(id) || n > 0 && id == ids[n-1] {
			return fault.New("INVALID_ARGUMENT", "task.retire-batch")
		}
	}
	app := q.Source.AppID()
	return q.Source.Update(ctx, func(c context.Context, tx storage.Tx) error {
		if err := ex.Changed(tx.Exec(c, "UPDATE task_capacity SET active=active WHERE slot=1")); err != nil {
			return err
		}
		now := q.Clock.Millis()
		if now < ex.RetentionMS {
			return fault.New("CONFLICT", "task.retention")
		}
		cutoff := now - ex.RetentionMS
		for _, id := range ids {
			if err := c.Err(); err != nil {
				return err
			}
			t, err := q.load(c, tx, id, false)
			if err != nil {
				return err
			}
			if err = q.authorize(c, tx, t.Spec, "retire"); err != nil {
				return err
			}
			if t.Policy != Local || t.State != "succeeded" && t.State != "cancelled" && t.State != "failed" ||
				t.Created > cutoff || t.Completed <= 0 || t.Completed > cutoff {
				return fault.New("CONFLICT", "task.retention")
			}
			// If the schedule has not crossed the firing, its FK must continue
			// to prevent deletion. Verify that explicitly to return a useful error.
			var blocked int
			if err = tx.QueryRow(c, `SELECT COUNT(*) FROM schedule_firings f JOIN task_schedules s ON f.app_id=s.app_id AND f.schedule_id=s.schedule_id WHERE f.app_id=? AND f.task_id=? AND (s.revision<f.schedule_revision OR (s.revision=f.schedule_revision AND s.last_evaluated_at<f.scheduled_at_utc))`, app, id).Scan(&blocked); err != nil {
				return err
			}
			if blocked != 0 {
				return fault.New("CONFLICT", "task.firing-history")
			}
			if _, err = tx.Exec(c, "DELETE FROM schedule_firings WHERE app_id=? AND task_id=?", app, id); err != nil {
				return err
			}
			if _, err = tx.Exec(c, "DELETE FROM task_attempts WHERE app_id=? AND task_id=? AND outcome IN ('succeeded','failed','retry','cancelled')", app, id); err != nil {
				return err
			}
			if err = ex.Changed(tx.Exec(c, "DELETE FROM tasks WHERE app_id=? AND task_id=? AND state=? AND attempt=? AND completed_at=?", app, id, t.State, t.Number, t.Completed)); err != nil {
				return err
			}
		}
		return ex.Changed(tx.Exec(c, "UPDATE task_capacity SET retained=retained-? WHERE slot=1 AND retained>=active+?", len(ids), len(ids)))
	})
}
