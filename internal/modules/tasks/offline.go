//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package tasks

import (
	"context"
	"database/sql"
	"regexp"

	"fons.dev/fons/internal/fault"
	ex "fons.dev/fons/internal/modules/execution"
)

// Sent identifies the original effect, across the ownership change. Only
// the encrypted inventory contains target references and request keys.
type Sent struct {
	ID     string `json:"task_id"`
	Number int64  `json:"attempt,string"`
	Policy string `json:"policy"`
	Target string `json:"target_ref"`
	Key    string `json:"idempotency_key"`
	Digest string `json:"request_digest"`
}

var digestID = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (s Sent) Valid(storageID, lineage string) bool {
	return taskID.MatchString(s.ID) && s.Number > 0 && (s.Policy == Manual || s.Policy == Lookup) &&
		ex.Names(s.Target) && digestID.MatchString(s.Digest) && s.Key == storageID+"."+lineage+"."+s.ID+".effect"
}

func badTask() error { return fault.New("NOT_READY", "recovery.task-integrity") }

// InspectTasks reads the maintenance transaction only. Validate every retained
// input with the same decoder as the worker, then check the sending attempt.
// The caller defines the supported local execution profile.
func InspectTasks(c context.Context, q *sql.Conn, app, storageID, lineage string, local func(Spec) bool) ([]Sent, error) {
	rows, e := q.QueryContext(c, "SELECT "+fields+" FROM tasks WHERE app_id=$1 ORDER BY task_id LIMIT 32769", app)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var count int
	for rows.Next() {
		count++
		t, e := scan(rows)
		if e != nil || !taskID.MatchString(t.ID) || count > 32768 || t.Policy == Local && (!local(t.Spec) || t.State == "unknown") {
			return nil, badTask()
		}
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	var ok bool
	if e = q.QueryRowContext(c, `SELECT NOT EXISTS(
    SELECT 1 FROM tasks t WHERE app_id<>$1
       OR attempt<>(SELECT COUNT(*) FROM task_attempts a WHERE a.app_id=t.app_id AND a.task_id=t.task_id)
       OR (CASE WHEN recovery_policy='idempotent_retry' THEN 0 ELSE 1 END)<>(SELECT COUNT(*) FROM task_steps s WHERE s.app_id=t.app_id AND s.task_id=t.task_id))
    AND NOT EXISTS(SELECT 1 FROM task_attempts a JOIN tasks t ON a.app_id=t.app_id AND a.task_id=t.task_id
        WHERE a.attempt>t.attempt OR a.processor_release<>t.processor_release OR
        (a.outcome='running')<>(a.attempt=t.attempt AND t.state IN ('running','cancelling')))
    AND NOT EXISTS(SELECT 1 FROM tasks WHERE state IN ('running','cancelling') AND attempt=0)`, app).Scan(&ok); e != nil {
		return nil, e
	}
	if !ok {
		return nil, badTask()
	}
	rows, e = q.QueryContext(c, `SELECT t.task_id,t.attempt,t.state,t.recovery_policy,t.target_ref,t.input_digest,
        s.idempotency_key,s.state,COALESCE(s.target_receipt_ref,''),a.owner_lineage,a.outcome,COALESCE(a.result_ref,''),COALESCE(r.evidence,''),COALESCE(r.outcome,''),
        s.step_id='effect' AND s.request_digest=t.input_digest AND s.target_ref=t.target_ref AND s.contract_version=t.contract_version
        FROM tasks t JOIN task_steps s ON s.app_id=t.app_id AND s.task_id=t.task_id
        LEFT JOIN task_attempts a ON a.app_id=t.app_id AND a.task_id=t.task_id AND a.attempt=t.attempt
        LEFT JOIN task_reconciliations r ON r.app_id=t.app_id AND r.task_id=t.task_id AND r.attempt=t.attempt
        WHERE t.app_id=$1 ORDER BY t.task_id`, app)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var pending []Sent
	for rows.Next() {
		var s Sent
		var task, step, receipt, original, outcome, result, proof, settled string
		if e = rows.Scan(&s.ID, &s.Number, &task, &s.Policy, &s.Target, &s.Digest, &s.Key, &step, &receipt, &original, &outcome, &result, &proof, &settled, &ok); e != nil {
			return nil, badTask()
		}
		if !ok || !taskID.MatchString(original) || !s.Valid(storageID, original) {
			return nil, badTask()
		}
		if task == "succeeded" && step == "succeeded" && ex.Names(receipt) {
			if outcome == "succeeded" && result == receipt && proof == "" && settled == "" || outcome == "unknown" && proof == receipt && settled == "succeeded" {
				continue
			}
			return nil, badTask()
		}
		ended := task == "unknown" && step == "unknown" && outcome == "unknown"
		interrupted := (task == "running" || task == "cancelling") && step == "running" && outcome == "running"
		if original != lineage || (!ended && !interrupted) || proof != "" || settled != "" || receipt != "" || result != "" {
			return nil, badTask()
		}
		pending = append(pending, s)
	}
	return pending, rows.Err()
}

// ConfirmSent only runs against validated, unpublished copies in a pinned
// maintenance transaction. Never submit, retry or recalculate the sending key.
func ConfirmSent(c context.Context, q *sql.Conn, app string, s Sent, reference string, now int64) error {
	if !ex.Names(reference) {
		return badTask()
	}
	if _, e := q.ExecContext(c, `UPDATE task_attempts SET outcome='unknown',finished_at=$1
        WHERE app_id=$2 AND task_id=$3 AND attempt=$4 AND outcome='running'`, now, app, s.ID, s.Number); e != nil {
		return e
	}
	if e := ex.Changed(q.ExecContext(c, `INSERT INTO task_reconciliations(app_id,task_id,attempt,evidence,outcome,checked_at)
        SELECT app_id,task_id,attempt,$1,'succeeded',$2 FROM task_attempts WHERE app_id=$3 AND task_id=$4 AND attempt=$5 AND outcome='unknown'`, reference, now, app, s.ID, s.Number)); e != nil {
		return e
	}
	if e := ex.Changed(q.ExecContext(c, `UPDATE task_steps SET state='succeeded',target_receipt_ref=$1,last_checked_at=$2
        WHERE app_id=$3 AND task_id=$4 AND step_id='effect' AND target_ref=$5 AND idempotency_key=$6 AND request_digest=$7 AND state IN ('running','unknown')`, reference, now, app, s.ID, s.Target, s.Key, s.Digest)); e != nil {
		return e
	}
	if e := ex.Changed(q.ExecContext(c, `UPDATE tasks SET state='succeeded',next_run_at=$1,completed_at=$1,last_error_code=NULL
        WHERE app_id=$2 AND task_id=$3 AND attempt=$4 AND state IN ('running','cancelling','unknown') AND recovery_policy=$5 AND input_digest=$6`, now, app, s.ID, s.Number, s.Policy, s.Digest)); e != nil {
		return e
	}
	return ex.Changed(q.ExecContext(c, "UPDATE task_capacity SET active=active-1 WHERE slot=1 AND active>0"))
}
