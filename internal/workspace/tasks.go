//go:build fons_data

package workspace

import (
	"context"
	"encoding/json"
	"time"

	"fons.dev/fons/internal/fault"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/modules/tasks"
	"fons.dev/fons/internal/storage"
)

const counterOwner = "example.counter"
const counterContract = "example.counter.increment"
const deployment = "deployment.counter"

func taskEffects() storage.Migration {
	return storage.Migration{Owner: counterOwner, ID: "0001", SQL: `CREATE TABLE example_counter(
 slot INTEGER PRIMARY KEY CHECK(slot=1), increments BIGINT NOT NULL CHECK(increments>=0)
);
INSERT INTO example_counter VALUES(1,0);
CREATE TABLE example_counter_grant(
 slot INTEGER PRIMARY KEY CHECK(slot=1), expires_at BIGINT NOT NULL CHECK(expires_at>=0),
 revision BIGINT NOT NULL CHECK(revision>0)
);
INSERT INTO example_counter_grant VALUES(1,0,1);`}
}

func counterSpec(key string) tasks.Spec {
	return tasks.Spec{Owner: counterOwner, Contract: counterContract, Version: "1.0.0",
		Scope: "operator", Key: key, Initiator: "local", Identity: deployment, Release: "counter/v1", Policy: tasks.Local,
		Input: json.RawMessage(`{}`), Resource: json.RawMessage(`{"counter":"local"}`)}
}

func (h *Host) queue() tasks.Queue {
	return tasks.Queue{Source: h.primary, Authorize: func(c context.Context, tx storage.Tx, s tasks.Spec, purpose string) error {
		allowed := counterSpec(s.Key)
		if s.Contract != allowed.Contract || s.Version != allowed.Version || s.Release != allowed.Release {
			return fault.New("UNSUPPORTED_VERSION", "counter.release")
		}
		var resource struct {
			Counter string `json:"counter"`
		}
		if s.Owner != allowed.Owner || s.Policy != tasks.Local || s.Target != "" || s.Identity != allowed.Identity || s.Initiator != allowed.Initiator || decode(s.Input, &struct{}{}) != nil || decode(s.Resource, &resource) != nil || resource.Counter != "local" {
			return fault.New("FORBIDDEN", "counter.scope")
		}
		// Inspecting, cancelling and editing schedules are local operator
		// capabilities. Firing and execution always require a live grant.
		if purpose == "inspect" || purpose == "cancel" || purpose == "schedule" || purpose == "retire" {
			return nil
		}
		var expires int64
		if e := tx.QueryRow(c, `SELECT expires_at FROM example_counter_grant WHERE slot=1`).Scan(&expires); e != nil {
			return e
		}
		if time.Now().UnixMilli() >= expires {
			return fault.New("FORBIDDEN", "counter.grant")
		}
		return nil
	}}
}
func counterEffect(c context.Context, tx storage.Tx, t tasks.Task) (string, error) {
	return "counter." + t.ID, ex.Changed(tx.Exec(c, `UPDATE example_counter SET increments=increments+1 WHERE slot=1 AND increments<9223372036854775807`))
}

type taskGrant struct {
	Revision int64 `json:"expected_revision,string"`
	Expires  int64 `json:"expires_at_ms,string"`
}

func (h *Host) taskCall(c context.Context, method string, raw json.RawMessage) (any, error) {
	q := h.queue()
	switch method {
	case "task.grant":
		var v taskGrant
		if e := decode(raw, &v); e != nil {
			return nil, e
		}
		if v.Revision <= 0 || v.Expires != 0 && v.Expires <= time.Now().UnixMilli() {
			return nil, invalid("grant")
		}
		err := h.gate.Exclusive(c, func(x context.Context) error {
			return h.primary.Update(x, func(ctx context.Context, tx storage.Tx) error {
				return ex.Changed(tx.Exec(ctx, `UPDATE example_counter_grant SET expires_at=?,revision=revision+1 WHERE slot=1 AND revision=? AND revision<9223372036854775807`, v.Expires, v.Revision))
			})
		})
		if err != nil {
			return nil, err
		}
		return h.executionStatus(c)
	case "task.list":
		var v struct {
			After string `json:"after_task_id"`
		}
		if e := decode(raw, &v); e != nil {
			return nil, e
		}
		entries, e := q.ListLocal(c, v.After)
		if e != nil {
			return nil, e
		}
		return map[string]any{"tasks": entries}, nil
	case "task.retire":
		var v struct {
			IDs []string `json:"task_ids"`
		}
		if e := decode(raw, &v); e != nil {
			return nil, e
		}
		if e := q.RetireLocal(c, v.IDs); e != nil {
			return nil, e
		}
		return map[string]int{"retired": len(v.IDs)}, nil
	case "task.submit":
		var v struct {
			Key string `json:"idempotency_key"`
		}
		if e := decode(raw, &v); e != nil {
			return nil, e
		}
		id, e := q.Submit(c, counterSpec(v.Key))
		if e != nil {
			return nil, e
		}
		return map[string]string{"task_id": id}, nil
	case "task.get", "task.cancel", "task.resume":
		var v struct {
			ID string `json:"task_id"`
		}
		if e := decode(raw, &v); e != nil {
			return nil, e
		}
		if method == "task.cancel" {
			if e := q.Cancel(c, v.ID); e != nil {
				return nil, e
			}
		}
		if method == "task.resume" {
			if e := q.Resume(c, v.ID); e != nil {
				return nil, e
			}
		}
		return q.Get(c, v.ID)
	case "task.schedule":
		var v struct {
			ID         string `json:"schedule_id"`
			Revision   int64  `json:"expected_revision,string"`
			Expression string `json:"expression"`
			Zone       string `json:"timezone"`
			Policy     string `json:"misfire_policy"`
			Limit      int    `json:"catch_up_limit"`
			Enabled    bool   `json:"enabled"`
		}
		if e := decode(raw, &v); e != nil {
			return nil, e
		}
		s := tasks.Schedule{ID: v.ID, Expression: v.Expression, Zone: v.Zone, Policy: v.Policy, Limit: v.Limit, Enabled: v.Enabled, Template: counterSpec("firing")}
		if e := q.SaveSchedule(c, s, v.Revision); e != nil {
			return nil, e
		}
		return map[string]any{"schedule_id": s.ID, "revision": decimal(v.Revision + 1), "tzdb_version": tasks.TZVersion}, nil
	case "task.scan":
		var v struct {
			ID string `json:"schedule_id"`
		}
		if e := decode(raw, &v); e != nil {
			return nil, e
		}
		return q.Scan(c, v.ID)
	default:
		return nil, fault.New("NOT_FOUND", "workspace.task")
	}
}
