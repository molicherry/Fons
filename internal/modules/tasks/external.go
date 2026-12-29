//go:build fons_data

package tasks

import (
	"context"
	"time"

	"fons.dev/fons/internal/fault"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/storage"
)

type Step struct {
	Target, Key, Digest, State string
}
type Service interface {
	TargetRef() string
	Apply(context.Context, Step, Spec) (receipt string, err error)
}
type Evidence struct {
	Applied   bool
	Reference string
}

// A negative result must be authoritative, including exclusion of any
// delayed first request. A temporary miss is an error, never such proof.
type Inspector interface {
	TargetRef() string
	Lookup(context.Context, Step) (Evidence, error)
}

func (q Queue) step(c context.Context, tx storage.Tx, t Task) (s Step, err error) {
	err = tx.QueryRow(c, `SELECT target_ref,idempotency_key,request_digest,state FROM task_steps WHERE app_id=? AND task_id=? AND step_id='effect'`, q.Source.AppID(), t.ID).Scan(&s.Target, &s.Key, &s.Digest, &s.State)
	if err == nil && (s.Target != t.Target || s.Digest != t.Digest || s.Key != q.Source.Namespace()+"."+t.ID+".effect") {
		err = fault.New("CONFLICT", "step.identity")
	}
	return
}
func (q Queue) markStep(c context.Context, tx storage.Tx, t Task, state, receipt string) error {
	return ex.Changed(tx.Exec(c, `UPDATE task_steps SET state=?,target_receipt_ref=?,last_checked_at=? WHERE app_id=? AND task_id=? AND step_id='effect' AND request_digest=?`, state, nullable(receipt), q.Clock.Millis(), q.Source.AppID(), t.ID, t.Digest))
}

// The durable sending marker precedes the remote call. Concurrent workers
// cannot both start it. A late completion cannot overwrite a reclaimed claim.
func (q Queue) RunExternal(ctx context.Context, a Attempt, client Service) error {
	if client == nil {
		return fault.New("INVALID_ARGUMENT", "step.service")
	}
	var step Step
	var spec Spec
	err := q.Source.Update(ctx, func(c context.Context, tx storage.Tx) error {
		t, e := q.current(c, tx, a)
		if e != nil {
			return e
		}
		if t.Policy == Local || client.TargetRef() != t.Target {
			return fault.New("INVALID_ARGUMENT", "step.target")
		}
		original, e := q.step(c, tx, t)
		if e != nil {
			return e
		}
		if original.State != "pending" {
			return fault.New("CONFLICT", "step.started")
		}
		if t.State == "cancelling" {
			return q.finish(c, tx, t, a.ID, "cancelled", "", "")
		}
		if e = q.authorize(c, tx, t.Spec, "execute"); e != nil {
			return q.finish(c, tx, t, a.ID, "blocked", fault.Public(e).Code, "")
		}
		step, spec = original, t.Spec
		return q.markStep(c, tx, t, "running", "")
	})
	if err != nil || step.Key == "" {
		return err
	}
	request, cancel := context.WithTimeout(ctx, 5*time.Second)
	receipt, sendErr := client.Apply(request, step, spec)
	cancel()
	// Caller cancellation does not turn a potentially sent request into an
	// unsent one. Finish under a separate bounded cleanup context.
	settle, done := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer done()
	return q.Source.Update(settle, func(c context.Context, tx storage.Tx) error {
		t, e := q.current(c, tx, a)
		if e != nil {
			return e
		}
		if sendErr == nil && ex.Names(receipt) {
			if e = q.markStep(c, tx, t, "succeeded", receipt); e != nil {
				return e
			}
			return q.finish(c, tx, t, a.ID, "succeeded", "", receipt)
		}
		if e = q.markStep(c, tx, t, "unknown", ""); e != nil {
			return e
		}
		code := "step.unconfirmed"
		if t.State == "cancelling" {
			code = "cancel.unconfirmed"
		}
		return q.finish(c, tx, t, a.ID, "unknown", code, "")
	})
}

func (q Queue) CheckExternal(ctx context.Context, id string, inspector Inspector) error {
	if inspector == nil {
		return fault.New("INVALID_ARGUMENT", "step.inspector")
	}
	var step Step
	var number int64
	err := q.Source.Read(ctx, func(c context.Context, tx storage.Tx) error {
		t, e := q.load(c, tx, id, false)
		if e != nil {
			return e
		}
		if t.State != "unknown" || t.Policy != Lookup || t.Target != inspector.TargetRef() {
			return fault.New("CONFLICT", "step.lookup")
		}
		if e = q.authorize(c, tx, t.Spec, "lookup"); e != nil {
			return e
		}
		number = t.Number
		step, e = q.step(c, tx, t)
		return e
	})
	if err != nil {
		return err
	}
	request, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	proof, err := inspector.Lookup(request, step)
	if err != nil {
		return fault.New("COMMIT_UNKNOWN", "step.lookup")
	}
	return q.settle(ctx, id, number, proof, "lookup")
}
func (q Queue) Reconcile(ctx context.Context, id string, attempt int64, proof Evidence) error {
	return q.settle(ctx, id, attempt, proof, "reconcile")
}
func (q Queue) settle(ctx context.Context, id string, attempt int64, proof Evidence, action string) error {
	if !ex.Names(proof.Reference) {
		return fault.New("INVALID_ARGUMENT", "step.evidence")
	}
	return q.Source.Update(ctx, func(c context.Context, tx storage.Tx) error {
		t, e := q.load(c, tx, id, true)
		if e != nil {
			return e
		}
		if t.State != "unknown" || t.Number != attempt {
			return fault.New("CONFLICT", "task.stale-attempt")
		}
		if e = q.authorize(c, tx, t.Spec, action); e != nil {
			return e
		}
		state, step, code := "succeeded", "succeeded", ""
		now := q.Clock.Millis()
		next := now
		if !proof.Applied {
			state, step, code = "failed", "failed", "step.absent"
			if t.LastError == "cancel.unconfirmed" {
				state = "cancelled"
			} else if t.Policy == Lookup && t.Number < ex.Attempts && now+ex.BackoffMS(t.Number) < t.Created+ex.RetentionMS {
				state, step = "retry-wait", "pending"
				next += ex.BackoffMS(t.Number)
			}
		}
		if _, e = tx.Exec(c, `INSERT INTO task_reconciliations(app_id,task_id,attempt,evidence,outcome,checked_at) VALUES(?,?,?,?,?,?)`, q.Source.AppID(), id, t.Number, proof.Reference, state, now); e != nil {
			return e
		}
		if e = q.markStep(c, tx, t, step, proof.Reference); e != nil {
			return e
		}
		return q.transition(c, tx, t, state, code, next)
	})
}
