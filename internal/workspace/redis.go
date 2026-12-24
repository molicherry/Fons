//go:build fons_data

package workspace

import (
	"context"
	"encoding/json"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/redis"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

type redisServices struct {
	mu          sync.Mutex
	cache       *redis.Cache
	opening     bool
	prefetched  atomic.Bool
	generation  string
	retry       time.Time
	facts       *redis.Facts
	factID      string
	initialized bool
}

func factMigration() storage.Migration {
	return storage.Migration{Owner: "fons.workspace-facts", ID: "0001", SQL: `CREATE TABLE workspace_fact_store(
 app_id TEXT PRIMARY KEY REFERENCES fons_meta(app_id),
 storage_identity TEXT UNIQUE NOT NULL CHECK(length(storage_identity)=32),
 initialized BOOLEAN NOT NULL
);`}
}

func (h *Host) startRedis(ctx context.Context) error {
	if !h.config.Facts {
		return nil
	}
	return h.primary.Update(ctx, func(c context.Context, tx storage.Tx) error {
		app := h.config.App
		_, e := tx.Exec(c, `INSERT INTO workspace_fact_store(app_id,storage_identity,initialized) VALUES(?,?,FALSE) ON CONFLICT(app_id) DO NOTHING`, app, core.Identity())
		if e != nil {
			return e
		}
		r := &h.data.redis
		return tx.QueryRow(c, `SELECT storage_identity,initialized FROM workspace_fact_store WHERE app_id=?`, app).Scan(&r.factID, &r.initialized)
	})
}
func (h *Host) closeRedis() {
	r := &h.data.redis
	if r.cache != nil {
		_ = r.cache.Close()
	}
	if r.facts != nil {
		_ = r.facts.Close()
	}
}

func (h *Host) openFacts(c context.Context, v redis.Maintenance) error {
	r := &h.data.redis
	if v.StorageID != r.factID || r.initialized && v.PreviousWriter == "" {
		return fault.New("CONFLICT", "facts.identity")
	}
	if !v.WritersStopped || !v.Reconciled {
		return unavailable("maintenance")
	}
	if r.facts != nil {
		_ = r.facts.Close()
		r.facts = nil
	}
	f, e := redis.OpenFacts(c, os.Getenv("FONS_FACTS"), h.primary.Ownership(), v)
	if e != nil {
		return e
	}
	if !r.initialized {
		// A lost SQL reply is reconciled at restart. Never expose a newly
		// provisioned writer before both independent decisions are confirmed.
		e = h.primary.Update(c, func(x context.Context, tx storage.Tx) error {
			return ex.Changed(tx.Exec(x, `UPDATE workspace_fact_store SET initialized=TRUE WHERE app_id=? AND storage_identity=? AND initialized=FALSE`, h.config.App, r.factID))
		})
		if e != nil {
			_ = f.Close()
			return fault.New("COMMIT_UNKNOWN", "facts.activation")
		}
		r.initialized = true
	}
	r.facts = f
	return nil
}

func (h *Host) factCall(c context.Context, method string, raw json.RawMessage) (out any, err error) {
	gate := h.gate.Shared
	if method == "facts.open" || method == "facts.close" {
		gate = h.gate.Exclusive
	}
	err = gate(c, func(x context.Context) error {
		if e := h.primary.Check(x); e != nil {
			return e
		}
		r := &h.data.redis
		status := func() map[string]any {
			return map[string]any{"storage_identity": r.factID, "initialized": r.initialized, "attached": r.facts != nil}
		}
		switch method {
		case "facts.open":
			var v redis.Maintenance
			if e := decode(raw, &v); e != nil {
				return e
			}
			if e := h.openFacts(x, v); e != nil {
				return e
			}
			out = status()
			return nil
		case "facts.review":
			var v struct {
				Previous string `json:"previous_writer"`
				Op       string `json:"operation_id"`
			}
			if e := decode(raw, &v); e != nil {
				return e
			}
			if r.facts != nil {
				return fault.New("CONFLICT", "facts.attached")
			}
			record, e := redis.InspectReceipt(x, os.Getenv("FONS_FACTS"), h.primary.Ownership(), r.factID, v.Previous, v.Op)
			if e != nil {
				return e
			}
			out = record
			return nil
		case "facts.close", "facts.status", "facts.inspect":
			if e := decode(raw, &struct{}{}); e != nil {
				return e
			}
			if method == "facts.close" && r.facts != nil {
				_ = r.facts.Close()
				r.facts = nil
			}
			value := status()
			if method == "facts.inspect" {
				token, e := redis.InspectWriter(x, os.Getenv("FONS_FACTS"), r.factID)
				if e != nil {
					return e
				}
				if token == "" && r.initialized {
					return unavailable("facts.missing")
				}
				value["previous_writer"] = token
			}
			out = value
			return nil
		}
		if r.facts == nil {
			return unavailable("maintenance")
		}
		var e error
		switch method {
		case "facts.put":
			var v struct {
				Op       string          `json:"operation_id"`
				Key      string          `json:"key"`
				Revision int64           `json:"expected_revision,string"`
				Value    json.RawMessage `json:"value"`
			}
			if e := decode(raw, &v); e != nil {
				return e
			}
			out, e = r.facts.Put(x, v.Op, v.Key, v.Revision, v.Value)
		case "facts.get":
			var v struct {
				Key string `json:"key"`
			}
			if e := decode(raw, &v); e != nil {
				return e
			}
			out, e = r.facts.Get(x, v.Key)
		case "facts.receipt":
			var v struct {
				Op string `json:"operation_id"`
			}
			if e := decode(raw, &v); e != nil {
				return e
			}
			out, e = r.facts.Receipt(x, v.Op)
		default:
			return fault.New("NOT_FOUND", "workspace.facts")
		}
		return e
	})
	if err != nil {
		return nil, err
	}
	return
}
