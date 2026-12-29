package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	fons "fons.dev/fons/sdk/go"
	"fons.dev/fons/sdk/host"
)

const schema = `CREATE TABLE ledger_runs(
 run_id TEXT PRIMARY KEY,
 workflow TEXT NOT NULL,
 observation TEXT NOT NULL,
 evidence_sha256 TEXT NOT NULL,
 conclusion TEXT NOT NULL CHECK(conclusion IN ('success','failure','cancelled')),
 state TEXT NOT NULL CHECK(state IN ('pending','confirmed','flagged')),
 revision INTEGER NOT NULL CHECK(revision IN (1,2))
);
CREATE TABLE ledger_events(
 run_id TEXT NOT NULL REFERENCES ledger_runs(run_id),
 revision INTEGER NOT NULL,
 operation_id TEXT NOT NULL UNIQUE,
 actor TEXT NOT NULL CHECK(actor IN ('intake','reviewer')),
 state TEXT NOT NULL,
 reason TEXT NOT NULL,
 PRIMARY KEY(run_id,revision)
)`

const queueIndex = `CREATE INDEX ledger_queue ON ledger_runs(state,run_id,workflow,revision)`

type summary struct {
	ID          string          `json:"run_id"`
	Revision    int             `json:"revision,string"`
	State       string          `json:"state"`
	Evidence    string          `json:"evidence_sha256,omitempty"`
	Observation json.RawMessage `json:"observation,omitempty"`
}

func read(r fons.Reader, id string) (summary, error) {
	s := summary{ID: id, State: "missing"}
	var body string
	err := r.Scan("SELECT revision,state,evidence_sha256,observation FROM ledger_runs WHERE run_id=?", []any{id}, &s.Revision, &s.State, &s.Evidence, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if fmt.Sprintf("%x", sha256.Sum256([]byte(body))) != s.Evidence {
		return s, errors.New("observation integrity")
	}
	s.Observation = json.RawMessage(body)
	return s, nil
}

func projection(_ context.Context, r fons.Reader, b json.RawMessage) (json.RawMessage, error) {
	var t target
	if host.Decode(b, &t) != nil {
		return nil, invalid()
	}
	if t.ID != "" {
		s, err := read(r, t.ID)
		if err != nil {
			return nil, err
		}
		return json.Marshal(s)
	}
	// The cursor is the last run ID in byte order. Pages are bounded.
	var rows string
	err := r.Scan(`SELECT json_group_array(json_object('run_id',run_id,'workflow',workflow,'revision',CAST(revision AS TEXT)))
 FROM (SELECT run_id,workflow,revision FROM ledger_runs WHERE state=? AND run_id>? ORDER BY run_id LIMIT 20)`, []any{t.State, t.After}, &rows)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"state": t.State, "rows": json.RawMessage(rows)})
}

func events(_ context.Context, r fons.Reader, b json.RawMessage) (json.RawMessage, error) {
	var t target
	if host.Decode(b, &t) != nil || t.ID == "" {
		return nil, invalid()
	}
	var rows string
	err := r.Scan(`SELECT json_group_array(json_object('revision',CAST(revision AS TEXT),'operation_id',operation_id,
  'actor',actor,'state',state,'reason',reason)) FROM
 (SELECT revision,operation_id,actor,state,reason FROM ledger_events WHERE run_id=? ORDER BY revision)`, []any{t.ID}, &rows)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"run_id": t.ID, "events": json.RawMessage(rows)})
}

func apply(_ context.Context, w fons.Writer, c fons.Change) (json.RawMessage, error) {
	var t target
	if host.Decode(c.Target, &t) != nil || t.ID == "" {
		return nil, invalid()
	}
	var actor, state, reason string
	var n int64
	var err error
	switch item := c.Plan.(type) {
	case observation:
		if item.ID != t.ID {
			return nil, invalid()
		}
		actor, state = "intake", "pending"
		body, _ := json.Marshal(item)
		pin := fmt.Sprintf("%x", sha256.Sum256(body))
		n, err = w.Exec(`INSERT INTO ledger_runs(run_id,workflow,observation,evidence_sha256,conclusion,state,revision)
   VALUES(?,?,?,?,?,'pending',1) ON CONFLICT(run_id) DO NOTHING`, item.ID, item.Workflow, string(body), pin, item.Conclusion)
	case decision:
		if item.ID != t.ID || item.Expected != "1" {
			return nil, invalid()
		}
		actor, state, reason = "reviewer", item.State, item.Reason
		// A non-successful workflow can only be flagged. This condition and
		// the reviewed digest are checked in the same write as the audit event.
		n, err = w.Exec(`UPDATE ledger_runs SET state=?,revision=2 WHERE run_id=? AND state='pending'
   AND revision=1 AND evidence_sha256=? AND (conclusion='success' OR ?='flagged')`, state, t.ID, item.Evidence, state)
	default:
		return nil, invalid()
	}
	if err != nil {
		return nil, err
	}
	if n != 1 {
		return nil, &fons.Error{Code: "CONFLICT"}
	}
	s, err := read(w, t.ID)
	if err != nil {
		return nil, err
	}
	n, err = w.Exec("INSERT INTO ledger_events(run_id,revision,operation_id,actor,state,reason) VALUES(?,?,?,?,?,?)",
		t.ID, s.Revision, c.OperationID, actor, state, reason)
	if err != nil {
		return nil, err
	}
	if n != 1 {
		return nil, errors.New("audit write")
	}
	return json.Marshal(s)
}
