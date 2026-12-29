//go:build fons_data

// Package tasks offers durable target-local work. Only registered owners
// supply effects, current authorization checks and external services.
package tasks

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"strings"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/storage"
)

//go:embed tasks.sqlite.sql
var sqliteDDL string

//go:embed tasks.postgres.sql
var pgDDL string

const (
	Local  = "idempotent_retry"
	Lookup = "query_then_decide"
	Manual = "manual_unknown"
)

const maxResource = 4096

func Migration(pg bool) storage.Migration {
	ddl := sqliteDDL
	if pg {
		ddl = pgDDL
	}
	return storage.Migration{Owner: "fons.tasks", ID: "0001", SQL: ddl + `
ALTER TABLE tasks ADD COLUMN recovery_policy TEXT NOT NULL DEFAULT 'idempotent_retry' CHECK(recovery_policy IN ('idempotent_retry','query_then_decide','manual_unknown'));
ALTER TABLE tasks ADD COLUMN target_ref TEXT NOT NULL DEFAULT '';
ALTER TABLE task_attempts ADD COLUMN deadline BIGINT NOT NULL DEFAULT 0;
CREATE TABLE task_capacity(slot INTEGER PRIMARY KEY CHECK (slot=1), active INTEGER NOT NULL CHECK(active BETWEEN 0 AND 4096), retained INTEGER NOT NULL CHECK(retained BETWEEN 0 AND 32768));
INSERT INTO task_capacity VALUES(1,0,0);
CREATE TABLE task_reconciliations(app_id TEXT NOT NULL, task_id TEXT NOT NULL, attempt INTEGER NOT NULL, evidence TEXT NOT NULL, outcome TEXT NOT NULL, checked_at BIGINT NOT NULL, PRIMARY KEY(app_id,task_id,attempt), FOREIGN KEY(app_id,task_id) REFERENCES tasks(app_id,task_id));
CREATE INDEX attempts_in_progress ON task_attempts(app_id,outcome,deadline);
CREATE INDEX schedules_due ON task_schedules(app_id,enabled,next_run_at);`}
}

type Spec struct {
	Owner     string          `json:"owner_id"`
	Contract  string          `json:"task_contract"`
	Version   string          `json:"contract_version"`
	Input     json.RawMessage `json:"input"`
	Scope     string          `json:"idempotency_scope"`
	Key       string          `json:"idempotency_key"`
	Initiator string          `json:"initiator_ref"`
	Identity  string          `json:"execution_identity_ref"`
	Resource  json.RawMessage `json:"resource_scope"`
	Release   string          `json:"processor_release"`
	Policy    string          `json:"recovery_policy"`
	Target    string          `json:"target_ref"`
}
type Task struct {
	Spec
	ID        string `json:"task_id"`
	State     string `json:"state"`
	Number    int64  `json:"attempt,string"`
	Next      int64  `json:"next_run_at_ms,string"`
	Created   int64  `json:"created_at_ms,string"`
	Completed int64  `json:"completed_at_ms,string,omitempty"`
	LastError string `json:"last_error_code,omitempty"`
	Digest    string `json:"input_digest"`
}
type Attempt struct {
	Task     Task
	ID       string
	Deadline int64
}
type Authorize func(context.Context, storage.Tx, Spec, string) error
type Queue struct {
	Source *core.Domain
	Clock  ex.Clock
	// Authorize re-resolves credentials, grants, expiry, contract and release
	// in the target commit section. The initiator alone grants no authority.
	Authorize Authorize
}

// Only call after scanning persisted tasks or templates. Enqueue and
// SaveSchedule check the original request bytes before storing anything.
func (s *Spec) restoreFields() (err error) {
	s.Input, err = ex.StoredField(s.Input, ex.MaxPayload)
	if err != nil {
		return err
	}
	s.Resource, err = ex.StoredField(s.Resource, maxResource)
	return err
}

func (s Spec) digest() (string, error) {
	if !ex.Names(s.Owner, s.Contract, s.Version, s.Scope, s.Key, s.Initiator, s.Identity, s.Release) ||
		!(s.Policy == Local && s.Target == "" || (s.Policy == Manual || s.Policy == Lookup) && ex.Names(s.Target)) ||
		len(s.Input) > ex.MaxPayload || len(s.Resource) > maxResource || !strings.HasPrefix(strings.TrimSpace(string(s.Input)), "{") || !strings.HasPrefix(strings.TrimSpace(string(s.Resource)), "{") {
		return "", fault.New("INVALID_ARGUMENT", "task.spec")
	}
	digest, e := jsonwire.Digest(s)
	if e != nil {
		return "", fault.New("INVALID_ARGUMENT", "task.input")
	}
	return digest, nil
}
func (q Queue) authorize(ctx context.Context, tx storage.Tx, s Spec, purpose string) error {
	if tx.SourceIdentity() != q.Source.Ownership().StorageIdentity {
		return fault.New("INVALID_ARGUMENT", "transaction.source-mismatch")
	}
	if q.Authorize == nil {
		return fault.New("FORBIDDEN", "task.policy")
	}
	return q.Authorize(ctx, tx, s, purpose)
}

// Enqueue participates in an owner's transaction, including inbox effects.
// Capacity and identity never advance if the owner transaction rolls back.
func (q Queue) Enqueue(c context.Context, tx storage.Tx, s Spec) (string, error) {
	digest, err := s.digest()
	if err != nil {
		return "", err
	}
	if err = q.authorize(c, tx, s, "enqueue"); err != nil {
		return "", err
	}
	app, now := q.Source.AppID(), q.Clock.Millis()
	if err = ex.Changed(tx.Exec(c, "UPDATE task_capacity SET active=active WHERE slot=1")); err != nil {
		return "", err
	}
	var id, old string
	var at int64
	err = tx.QueryRow(c, `SELECT task_id,input_digest,created_at FROM tasks WHERE app_id=? AND owner_id=? AND task_contract=? AND idempotency_scope=? AND idempotency_key=?`, app, s.Owner, s.Contract, s.Scope, s.Key).Scan(&id, &old, &at)
	if err == nil {
		if old != digest {
			return "", fault.New("CONFLICT", "task.digest")
		}
		if now-at >= ex.RetentionMS {
			return "", fault.New("CONFLICT", "task.retention-expired")
		}
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	res, err := tx.Exec(c, "UPDATE task_capacity SET active=active+1,retained=retained+1 WHERE slot=1 AND active<4096 AND retained<32768")
	if err != nil {
		return "", err
	}
	if n, e := res.RowsAffected(); e != nil || n != 1 {
		return "", fault.New("RESOURCE_EXHAUSTED", "task.capacity")
	}
	id = core.Identity()
	_, err = tx.Exec(c, `INSERT INTO tasks(app_id,task_id,owner_id,task_contract,contract_version,input,input_digest,idempotency_scope,idempotency_key,initiator_ref,execution_identity_ref,resource_scope,processor_release,recovery_policy,target_ref,state,next_run_at,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,'queued',?,?)`, app, id, s.Owner, s.Contract, s.Version, string(s.Input), digest, s.Scope, s.Key, s.Initiator, s.Identity, string(s.Resource), s.Release, s.Policy, s.Target, now, now)
	if err != nil {
		return "", err
	}
	if s.Policy != Local {
		_, err = tx.Exec(c, `INSERT INTO task_steps(app_id,task_id,step_id,contract_version,target_ref,idempotency_key,request_digest,state) VALUES(?,?,'effect',?,?,?,?,'pending')`, app, id, s.Version, s.Target, q.Source.Namespace()+"."+id+".effect", digest)
	}
	return id, err
}

func (q Queue) Submit(ctx context.Context, s Spec) (id string, err error) {
	err = q.Source.Update(ctx, func(c context.Context, tx storage.Tx) error { var e error; id, e = q.Enqueue(c, tx, s); return e })
	if err != nil {
		return "", err
	}
	return
}

const fields = `owner_id,task_contract,contract_version,input,idempotency_scope,idempotency_key,initiator_ref,execution_identity_ref,resource_scope,processor_release,recovery_policy,target_ref,task_id,state,attempt,next_run_at,created_at,COALESCE(completed_at,0),COALESCE(last_error_code,''),input_digest`

func scan(r storage.Row) (t Task, err error) {
	var input, resource string
	err = r.Scan(&t.Owner, &t.Contract, &t.Version, &input, &t.Scope, &t.Key, &t.Initiator, &t.Identity, &resource, &t.Release, &t.Policy, &t.Target, &t.ID, &t.State, &t.Number, &t.Next, &t.Created, &t.Completed, &t.LastError, &t.Digest)
	if err == nil {
		t.Input = []byte(input)
		t.Resource = []byte(resource)
		if err = t.restoreFields(); err != nil {
			return Task{}, err
		}
		if digest, e := t.Spec.digest(); e != nil || digest != t.Digest {
			err = fault.New("CONFLICT", "task.corrupt")
		}
	}
	return
}
func (q Queue) load(c context.Context, tx storage.Tx, id string, lock bool) (Task, error) {
	if lock {
		if _, e := tx.Exec(c, "UPDATE tasks SET attempt=attempt WHERE app_id=? AND task_id=?", q.Source.AppID(), id); e != nil {
			return Task{}, e
		}
	}
	t, err := scan(tx.QueryRow(c, "SELECT "+fields+" FROM tasks WHERE app_id=? AND task_id=?", q.Source.AppID(), id))
	if errors.Is(err, sql.ErrNoRows) {
		err = fault.New("NOT_FOUND", "task.missing")
	}
	return t, err
}
func (q Queue) Get(ctx context.Context, id string) (t Task, err error) {
	err = q.Source.Read(ctx, func(c context.Context, tx storage.Tx) error {
		var e error
		t, e = q.load(c, tx, id, false)
		if e != nil {
			return e
		}
		return q.authorize(c, tx, t.Spec, "inspect")
	})
	if err != nil {
		return Task{}, err
	}
	return
}

// MayHaveWork avoids entering write transactions just to poll empty
// queues. All running and cancelling tasks are candidates for an attempt
// check, including work from an earlier owner or generation. The worker
// must still select, fence and authorize work in the normal transactions.
func (q Queue) MayHaveWork(ctx context.Context) (bool, error) {
	var ready bool
	err := q.Source.Read(ctx, func(c context.Context, tx storage.Tx) error {
		app, now := q.Source.AppID(), q.Clock.Millis()
		return tx.QueryRow(c, `SELECT
   EXISTS (SELECT 1 FROM tasks WHERE app_id=? AND state IN ('queued','retry-wait') AND next_run_at<=?)
   OR EXISTS (SELECT 1 FROM tasks WHERE app_id=? AND state IN ('running','cancelling'))
   OR EXISTS (SELECT 1 FROM task_schedules WHERE app_id=? AND enabled=TRUE AND next_run_at<=?)`, app, now, app, app, now).Scan(&ready)
	})
	return ready && err == nil, err
}

func (q Queue) Claim(ctx context.Context) (a *Attempt, err error) {
	own := q.Source.Ownership()
	err = q.Source.Update(ctx, func(c context.Context, tx storage.Tx) error {
		now := q.Clock.Millis()
		var id string
		e := tx.QueryRow(c, `SELECT task_id FROM tasks WHERE app_id=? AND state IN ('queued','retry-wait') AND next_run_at<=? ORDER BY next_run_at,task_id LIMIT 1`, own.AppID, now).Scan(&id)
		if errors.Is(e, sql.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		t, e := q.load(c, tx, id, true)
		if e != nil {
			return e
		}
		if t.State != "queued" && t.State != "retry-wait" || t.Next > now {
			return nil
		}
		if t.Number >= ex.Attempts || t.Number > 0 && now >= t.Created+ex.RetentionMS {
			return q.transition(c, tx, t, "failed", "retry.exhausted", now)
		}
		if e = q.authorize(c, tx, t.Spec, "execute"); e != nil {
			f := fault.Public(e)
			if f.Code == "INTERNAL" {
				return e
			}
			return q.transition(c, tx, t, "blocked", f.Code, now)
		}
		if e = ex.Changed(tx.Exec(c, `UPDATE tasks SET state='running',attempt=attempt+1,last_error_code=NULL WHERE app_id=? AND task_id=? AND state=? AND attempt=?`, own.AppID, id, t.State, t.Number)); e != nil {
			return e
		}
		t.Number++
		t.State = "running"
		t.LastError = ""
		a = &Attempt{Task: t, ID: core.Identity(), Deadline: now + ex.LeaseMS}
		_, e = tx.Exec(c, `INSERT INTO task_attempts(app_id,task_id,attempt,attempt_id,owner_lineage,owner_term,host_epoch,source_generation,processor_release,started_at,deadline,outcome) VALUES(?,?,?,?,?,?,?,?,?,?,?,'running')`, own.AppID, id, t.Number, a.ID, own.OwnerLineage, own.OwnerTerm, own.HostEpoch, q.Source.Generation(), t.Release, now, a.Deadline)
		return e
	})
	if err != nil {
		return nil, err
	}
	return
}
