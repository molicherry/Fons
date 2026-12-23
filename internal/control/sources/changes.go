//go:build fons_data

package sources

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"time"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/storage"
)

type Registration struct {
	OperationID   string `json:"operation_id"`
	ID            string `json:"source_id"`
	ConnectionRef string `json:"connection_ref"`
}
type Change struct {
	OperationID string `json:"operation_id"`
	Key
	Source   string `json:"source_id"`
	Expected int64  `json:"expected_revision,string"`
}

func operation(c context.Context, tx storage.Tx, app, op, digest string) (string, error) {
	var state, old string
	e := tx.QueryRow(c, `SELECT state,request_digest FROM runtime_operations WHERE app_id=? AND operation_id=?`, app, op).Scan(&state, &old)
	if errors.Is(e, sql.ErrNoRows) {
		return "", nil
	}
	if e != nil {
		return "", e
	}
	if old != digest {
		return "", fault.New("CONFLICT", "operation.digest")
	}
	return state, nil
}
func record(c context.Context, tx storage.Tx, app, op, kind, id, digest string, expected int64, state, step string, request any) error {
	now := time.Now().UnixMilli()
	raw, err := json.Marshal(request)
	if err != nil {
		return err
	}
	_, err = tx.Exec(c, `INSERT INTO runtime_operations(app_id,operation_id,kind,target_id,request_digest,expected_revision,state,step,target_json,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, app, op, kind, id, digest, expected, state, step, string(raw), now, now)
	return err
}

// Register first pins a generated physical ID in the primary. A crash between
// target creation and confirmation can only resume against the same dataset.
// Once enabled, even recovery must never initialize an empty replacement.
func (r *Registry) Register(ctx context.Context, v Registration) error {
	if !namePattern.MatchString(v.ID) || v.ID == "primary" || !namePattern.MatchString(v.OperationID) || !refPattern.MatchString(v.ConnectionRef) {
		return fault.New("INVALID_ARGUMENT", "source.registration")
	}
	digest, err := jsonwire.Digest(v)
	if err != nil {
		return err
	}
	return r.gate.Exclusive(ctx, func(c context.Context) error {
		if r.closed {
			return fault.New("NOT_READY", "source.closed")
		}
		app := r.primary.AppID()
		var s *physical
		var done bool
		err := r.primary.Update(c, func(x context.Context, tx storage.Tx) error {
			state, e := operation(x, tx, app, v.OperationID, digest)
			if e != nil {
				return e
			}
			if state == "succeeded" {
				done = true
				return nil
			}
			if state == "staged" {
				s = r.byID[v.ID]
				if s == nil || s.enabled || s.ref != v.ConnectionRef {
					return storage.ErrMigration
				}
				return nil
			}
			if r.byID[v.ID] != nil || state != "" {
				return fault.New("CONFLICT", "source.exists")
			}
			if len(r.byID) >= MaxSources {
				return fault.New("RESOURCE_EXHAUSTED", "source.count")
			}
			s = &physical{Info: Info{ID: v.ID, StorageID: core.Identity(), Generation: core.Identity(), Driver: "postgres", Revision: 1, State: "preparing"}, ref: v.ConnectionRef}
			_, e = tx.Exec(x, `INSERT INTO data_sources(app_id,source_id,expected_storage_identity,driver_id,owner_id,connection_ref,namespace,usage,config_json,budget_json,config_revision,enabled) VALUES(?,?,?,'postgres','fons.sources',?,'main','business','{}',?,1,FALSE)`, app, v.ID, s.StorageID, s.ref, budget)
			if e != nil {
				return e
			}
			return record(x, tx, app, v.OperationID, "source.register", v.ID, digest, 0, "staged", "identity-reserved", v)
		})
		if err != nil || done {
			return err
		}
		r.byID[v.ID] = s
		if err = r.connect(c, s); err != nil {
			if e := r.observe(c, s, "blocked", "DEPENDENCY_BLOCKED"); e != nil {
				return e
			}
			return unavailable(err)
		}
		err = r.primary.Update(c, func(x context.Context, tx storage.Tx) error {
			changed, e := tx.Exec(x, `UPDATE data_sources SET enabled=TRUE WHERE app_id=? AND source_id=? AND enabled=FALSE AND expected_storage_identity=?`, app, v.ID, s.StorageID)
			if e != nil {
				return e
			}
			if n, e := changed.RowsAffected(); e != nil || n != 1 {
				return storage.ErrMigration
			}
			changed, e = tx.Exec(x, `UPDATE runtime_operations SET state='succeeded',step='effective',updated_at=? WHERE app_id=? AND operation_id=? AND state='staged'`, time.Now().UnixMilli(), app, v.OperationID)
			if e != nil {
				return e
			}
			if n, e := changed.RowsAffected(); e != nil || n != 1 {
				return storage.ErrMigration
			}
			return nil
		})
		if err != nil {
			s.State = "blocked"
			return err
		}
		s.enabled = true
		return nil
	})
}

func (r *Registry) Rebind(ctx context.Context, v Change) error {
	if !namePattern.MatchString(v.OperationID) || !namePattern.MatchString(v.Source) || v.Expected <= 0 || v.Expected == math.MaxInt64 {
		return fault.New("INVALID_ARGUMENT", "source.change")
	}
	digest, err := jsonwire.Digest(v)
	if err != nil {
		return err
	}
	app := r.primary.AppID()
	return r.gate.Exclusive(ctx, func(c context.Context) error {
		var state string
		if e := r.primary.Read(c, func(x context.Context, tx storage.Tx) error {
			var e error
			state, e = operation(x, tx, app, v.OperationID, digest)
			return e
		}); e != nil {
			return e
		}
		if state == "succeeded" {
			return nil
		}
		b, ok := r.bindings[v.Key]
		if !ok || r.closed {
			return fault.New("INVALID_ARGUMENT", "source.binding")
		}
		if state != "" || b.Revision != v.Expected || b.Source == v.Source {
			return fault.New("CONFLICT", "source.revision")
		}
		for _, id := range []string{b.Source, v.Source} {
			s := r.byID[id]
			if s == nil || !s.enabled || s.domain == nil || s.State != "ready" {
				return fault.New("DEPENDENCY_BLOCKED", "source.offline")
			}
			if err := s.domain.Check(c); err != nil {
				return err
			}
			if s.db != nil {
				if e := s.db.Barrier(c); e != nil {
					return unavailable(e)
				}
			}
		}
		err := r.primary.Update(c, func(x context.Context, tx storage.Tx) error {
			res, e := tx.Exec(x, `UPDATE data_source_bindings SET source_id=?,revision=revision+1 WHERE app_id=? AND owner_id=? AND binding_id=? AND source_id=? AND revision=?`, v.Source, app, v.Owner, v.ID, b.Source, v.Expected)
			if e != nil {
				return e
			}
			if n, e := res.RowsAffected(); e != nil || n != 1 {
				return fault.New("CONFLICT", "source.revision")
			}
			return record(x, tx, app, v.OperationID, "source.rebind", v.ID, digest, v.Expected, "succeeded", "effective", v)
		})
		if err != nil {
			// A lost response leaves both routing choices unsafe. Startup rereads
			// binding and operation together after the next ownership barrier.
			if fault.Public(err).Code == "COMMIT_UNKNOWN" {
				r.gate.Block()
			}
			return err
		}
		b.Revision++
		b.Source = v.Source
		r.bindings[v.Key] = b
		return nil
	})
}
