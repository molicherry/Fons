//go:build fons_data

package tasks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/storage"
)

func nullable(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func (q Queue) transition(c context.Context, tx storage.Tx, t Task, state, code string, next int64) error {
	var completed any
	if state == "succeeded" || state == "failed" || state == "cancelled" {
		completed = q.Clock.Millis()
		if err := ex.Changed(tx.Exec(c, "UPDATE task_capacity SET active=active-1 WHERE slot=1 AND active>0")); err != nil {
			return err
		}
	}
	return ex.Changed(tx.Exec(c, `UPDATE tasks SET state=?,next_run_at=?,completed_at=?,last_error_code=? WHERE app_id=? AND task_id=? AND state=? AND attempt=?`, state, next, completed, nullable(code), q.Source.AppID(), t.ID, t.State, t.Number))
}

func (q Queue) Resume(ctx context.Context, id string) error {
	return q.Source.Update(ctx, func(c context.Context, tx storage.Tx) error {
		t, e := q.load(c, tx, id, true)
		if e != nil {
			return e
		}
		if t.State != "blocked" {
			return fault.New("CONFLICT", "task.state")
		}
		if e = q.authorize(c, tx, t.Spec, "execute"); e != nil {
			return e
		}
		return q.transition(c, tx, t, "queued", "", q.Clock.Millis())
	})
}
func (q Queue) Cancel(ctx context.Context, id string) error {
	return q.Source.Update(ctx, func(c context.Context, tx storage.Tx) error {
		t, e := q.load(c, tx, id, true)
		if e != nil {
			return e
		}
		if e = q.authorize(c, tx, t.Spec, "cancel"); e != nil {
			return e
		}
		switch t.State {
		case "queued", "retry-wait", "blocked":
			return q.transition(c, tx, t, "cancelled", "", q.Clock.Millis())
		case "running":
			return q.transition(c, tx, t, "cancelling", "", q.Clock.Millis())
		case "cancelling", "cancelled":
			return nil
		default:
			return fault.New("CONFLICT", "task.state")
		}
	})
}

type attemptRecord struct {
	id, epoch, lineage, generation, release string
	term, deadline                          int64
}

func (q Queue) attempt(c context.Context, tx storage.Tx, t Task) (r attemptRecord, err error) {
	err = tx.QueryRow(c, `SELECT attempt_id,host_epoch,owner_lineage,source_generation,processor_release,owner_term,deadline FROM task_attempts WHERE app_id=? AND task_id=? AND attempt=? AND outcome='running'`, q.Source.AppID(), t.ID, t.Number).Scan(&r.id, &r.epoch, &r.lineage, &r.generation, &r.release, &r.term, &r.deadline)
	return
}
func (q Queue) valid(r attemptRecord) bool {
	own := q.Source.Ownership()
	return r.epoch == own.HostEpoch && r.term == own.OwnerTerm && r.lineage == own.OwnerLineage && r.generation == q.Source.Generation() && q.Clock.Millis() < r.deadline
}
func (q Queue) current(c context.Context, tx storage.Tx, a Attempt) (Task, error) {
	t, e := q.load(c, tx, a.Task.ID, true)
	if e != nil {
		return t, e
	}
	if (t.State != "running" && t.State != "cancelling") || t.Number != a.Task.Number || t.Digest != a.Task.Digest {
		return t, fault.New("CONFLICT", "task.stale-attempt")
	}
	r, e := q.attempt(c, tx, t)
	if e != nil {
		return t, e
	}
	if !q.valid(r) || r.id != a.ID || r.release != t.Release {
		return t, fault.New("CONFLICT", "task.stale-attempt")
	}
	return t, nil
}
func (q Queue) Checkpoint(ctx context.Context, a Attempt, checkpoint json.RawMessage) error {
	if len(checkpoint) > 8192 {
		return fault.New("RESOURCE_EXHAUSTED", "task.checkpoint")
	}
	v, e := jsonwire.Parse(checkpoint)
	if _, ok := v.(map[string]any); e != nil || !ok {
		return fault.New("INVALID_ARGUMENT", "task.checkpoint")
	}
	return q.Source.Update(ctx, func(c context.Context, tx storage.Tx) error {
		t, e := q.current(c, tx, a)
		if e != nil {
			return e
		}
		if t.State != "running" {
			return fault.New("CONFLICT", "task.cancel")
		}
		if e = q.authorize(c, tx, t.Spec, "execute"); e != nil {
			return e
		}
		return ex.Changed(tx.Exec(c, `UPDATE task_attempts SET checkpoint=? WHERE app_id=? AND task_id=? AND attempt=? AND attempt_id=? AND outcome='running'`, string(checkpoint), q.Source.AppID(), t.ID, t.Number, a.ID))
	})
}

func (q Queue) finish(c context.Context, tx storage.Tx, t Task, id, state, code, result string) error {
	now := q.Clock.Millis()
	next := now
	outcome := state
	if state == "retry-wait" {
		next += ex.BackoffMS(t.Number)
		outcome = "retry"
		if t.Number >= ex.Attempts || next >= t.Created+ex.RetentionMS {
			state = "failed"
			outcome = state
			code = "retry.exhausted"
		}
	}
	if state == "blocked" {
		outcome = "failed"
	}
	if err := ex.Changed(tx.Exec(c, `UPDATE task_attempts SET outcome=?,finished_at=?,result_ref=? WHERE app_id=? AND task_id=? AND attempt=? AND attempt_id=? AND outcome='running'`, outcome, now, nullable(result), q.Source.AppID(), t.ID, t.Number, id)); err != nil {
		return err
	}
	return q.transition(c, tx, t, state, code, next)
}

type Effect func(context.Context, storage.Tx, Task) (string, error)

// RunLocal permits only transaction-local effects. A failed effect is rolled
// back before recording a retry. No second write follows an uncertain commit.
func (q Queue) RunLocal(ctx context.Context, a Attempt, effect Effect) error {
	if effect == nil {
		return fault.New("INVALID_ARGUMENT", "task.effect")
	}
	var rejected error
	err := q.Source.Update(ctx, func(c context.Context, tx storage.Tx) error {
		t, e := q.current(c, tx, a)
		if e != nil {
			return e
		}
		if t.Policy != Local {
			return fault.New("INVALID_ARGUMENT", "task.external")
		}
		if t.State == "cancelling" {
			return q.finish(c, tx, t, a.ID, "cancelled", "", "")
		}
		if e = q.authorize(c, tx, t.Spec, "execute"); e != nil {
			return q.finish(c, tx, t, a.ID, "blocked", fault.Public(e).Code, "")
		}
		result, e := effect(c, tx, t)
		if e == nil && result != "" && !ex.Names(result) {
			e = fault.New("INVALID_ARGUMENT", "task.result-reference")
		}
		if e != nil {
			rejected = e
			return e
		}
		return q.finish(c, tx, t, a.ID, "succeeded", "", result)
	})
	if rejected == nil || !errors.Is(err, rejected) {
		return err
	}
	return q.Source.Update(ctx, func(c context.Context, tx storage.Tx) error {
		t, e := q.current(c, tx, a)
		if e != nil {
			return e
		}
		if t.State == "cancelling" {
			return q.finish(c, tx, t, a.ID, "cancelled", "", "")
		}
		state := "retry-wait"
		f := fault.Public(rejected)
		if f.Code == "INVALID_ARGUMENT" || f.Code == "FORBIDDEN" || f.Code == "UNSUPPORTED_VERSION" {
			state = "failed"
		}
		return q.finish(c, tx, t, a.ID, state, f.Code, "")
	})
}

// RecoverOne resolves one interrupted claim, never a live same-term worker.
// A local effect could only have committed with its terminal task state.
func (q Queue) RecoverOne(ctx context.Context) (id string, err error) {
	own := q.Source.Ownership()
	err = q.Source.Update(ctx, func(c context.Context, tx storage.Tx) error {
		var candidate string
		e := tx.QueryRow(c, `SELECT t.task_id FROM tasks t JOIN task_attempts a ON a.app_id=t.app_id AND a.task_id=t.task_id AND a.attempt=t.attempt WHERE t.app_id=? AND t.state IN ('running','cancelling') AND a.outcome='running' AND (a.deadline<=? OR a.owner_lineage<>? OR a.owner_term<>? OR a.host_epoch<>? OR a.source_generation<>? OR (t.state='cancelling' AND t.recovery_policy='idempotent_retry')) ORDER BY a.started_at,t.task_id LIMIT 1`, own.AppID, q.Clock.Millis(), own.OwnerLineage, own.OwnerTerm, own.HostEpoch, q.Source.Generation()).Scan(&candidate)
		if errors.Is(e, sql.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		t, e := q.load(c, tx, candidate, true)
		if e != nil {
			return e
		}
		if t.State != "running" && t.State != "cancelling" {
			return nil
		}
		r, e := q.attempt(c, tx, t)
		if e != nil {
			return e
		}
		if q.valid(r) && !(t.State == "cancelling" && t.Policy == Local) {
			return nil
		}
		if r.release != t.Release {
			return fault.New("CONFLICT", "task.release-drift")
		}
		id = candidate
		if t.Policy != Local {
			step, e := q.step(c, tx, t)
			if e != nil {
				return e
			}
			if step.State != "pending" {
				if e = q.markStep(c, tx, t, "unknown", ""); e != nil {
					return e
				}
				code := "step.unconfirmed"
				if t.State == "cancelling" {
					code = "cancel.unconfirmed"
				}
				return q.finish(c, tx, t, r.id, "unknown", code, "")
			}
		}
		if t.State == "cancelling" {
			return q.finish(c, tx, t, r.id, "cancelled", "", "")
		}
		return q.finish(c, tx, t, r.id, "retry-wait", "attempt.interrupted", "")
	})
	if err != nil {
		return "", err
	}
	return
}
