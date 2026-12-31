//go:build fons_data

package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/control/sources"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/modules/events"
	"fons.dev/fons/internal/modules/tasks"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/postgres"
)

const hasData = true

var records = sources.Key{Owner: headless.ModuleID, ID: "records"}
var reference = sources.Key{Owner: "example.reference", ID: "display"}

type dataServices struct {
	registry   *sources.Registry
	redis      redisServices
	execution  executionServices
	publishers chan struct{}
	groups     *core.WriteGroups
}

func pgMigrations() []storage.Migration { return postgres.ControlMigrations() }
func openPG(c context.Context, v Config, init bool) (storage.Database, error) {
	db, e := postgres.OpenBoundPrimary(c, os.Getenv("FONS_PRIMARY"), v.App, v.StorageID, v.RecoveryLineage, init, historyMigration())
	if e != nil {
		switch {
		case errors.Is(e, postgres.ErrOccupied):
			e = local.ErrLocked
		case errors.Is(e, postgres.ErrIdentity):
			e = invalid("primary.identity")
		case errors.Is(e, storage.ErrOwnershipLost), errors.Is(e, storage.ErrCommitUnknown), errors.Is(e, storage.ErrMigration):
		default:
			e = unavailable("primary.connection")
		}
		return nil, e
	}
	return db, nil
}
func (h *Host) businessMigrations(pg, primary bool) []storage.Migration {
	inventory := headless.Migrations()
	if pg {
		inventory = headless.PostgresMigrations(primary)
		if !primary {
			inventory = append(inventory, postgres.Receipts())
		}
	}
	if h.config.Events {
		inventory = append(inventory, events.OutboxMigration(pg))
	}
	return inventory
}
func (h *Host) dataMigrations() (out []storage.Migration) {
	pg := h.config.Driver == "postgres"
	if h.config.Sources {
		out = append(out, sources.Migration(pg))
	}
	if h.config.Events {
		out = append(out, events.InboxMigration(pg), eventEffects())
	}
	if h.config.Tasks {
		out = append(out, tasks.Migration(pg), taskEffects())
	}
	if h.config.Facts {
		out = append(out, factMigration())
	}
	return
}

func (h *Host) prepareStore(c context.Context, db storage.Database) error {
	epoch := db.Ownership().HostEpoch
	if e := db.Migrate(c, epoch, h.businessMigrations(true, false)); e != nil {
		return e
	}
	if e := db.Write(c, epoch, func(x context.Context, tx storage.Tx) error {
		_, e := tx.Exec(x, `INSERT INTO fons_idempotency_windows(app_id,command_id,window_epoch,retry_window_ms,retired_before)
      VALUES(?,?,?,?,0) ON CONFLICT(app_id,command_id) DO NOTHING`, db.AppID(), headless.CommandID, core.Identity(), headless.RetryWindowMS)
		return e
	}); e != nil {
		return e
	}
	return h.registerWindow(c, db)
}
func (h *Host) startData(c context.Context) error {
	if h.config.Events && (h.config.Driver == "postgres" || h.config.Sources) {
		h.data.publishers = make(chan struct{}, 2)
		h.data.groups = core.NewWriteGroups(h.data.publishers)
	}
	if e := h.attachStream(c, h.primary); e != nil {
		return e
	}
	if h.config.Sources {
		r, e := sources.Open(c, h.gate, h.primary, h.config.Driver, sources.Options{
			Keys: []sources.Key{records, reference}, Resolve: os.Getenv, Prepare: h.prepareStore, OnAttach: h.attachStream,
		})
		if e != nil {
			return e
		}
		h.data.registry = r
		if h.config.RecoveryLineage != "" {
			status, err := r.Status(c)
			if err != nil {
				return err
			}
			for _, s := range status.Sources {
				if s.State != "ready" {
					return unavailable("recovery.source")
				}
			}
		}
	}
	return h.startRedis(c)
}
func (h *Host) closeData() {
	h.closeRedis()
	if h.data.registry != nil {
		h.data.registry.Close()
	}
}
func (h *Host) withLease(ctx context.Context, key sources.Key, f func(context.Context, *core.Domain, int64) error) error {
	return h.gate.Shared(ctx, func(c context.Context) error {
		if h.primary.Pending() {
			return fault.New("COMMIT_UNKNOWN", "workspace.control")
		}
		if h.data.registry == nil {
			return f(c, h.primary, 1)
		}
		l, e := h.data.registry.Acquire(c, key)
		if e != nil {
			return e
		}
		defer l.Release()
		return f(c, l.Domain, l.Binding.Revision)
	})
}
func (h *Host) active(ctx context.Context, f func(context.Context, *core.Domain, int64) error) error {
	return h.withLease(ctx, records, f)
}

func (h *Host) domainByIdentity(c context.Context, id string) (*core.Domain, error) {
	if id == h.config.StorageID {
		return h.primary, h.primary.Check(c)
	}
	if r := h.data.registry; r != nil {
		v, e := r.Status(c)
		if e != nil {
			return nil, e
		}
		for _, s := range v.Sources {
			if s.StorageID == id {
				return r.Domain(c, s.ID)
			}
		}
	}
	return nil, unavailable("identity")
}

func (h *Host) dataCall(c context.Context, method string, raw json.RawMessage) (any, error) {
	switch {
	case strings.HasPrefix(method, "source."):
		if !h.config.Sources {
			return nil, disabled()
		}
		return h.sourceCall(c, method, raw)
	case method == "cache.get":
		if !h.config.Cache {
			return nil, disabled()
		}
		return h.display(c, raw)
	case strings.HasPrefix(method, "facts."):
		if !h.config.Facts {
			return nil, disabled()
		}
		return h.factCall(c, method, raw)
	case strings.HasPrefix(method, "task."), strings.HasPrefix(method, "event."), method == "execution.status":
		return h.executionCall(c, method, raw)
	}
	return nil, fault.New("NOT_FOUND", "workspace.method")
}

func (h *Host) sourceCall(c context.Context, method string, raw json.RawMessage) (any, error) {
	r := h.data.registry
	switch method {
	case "source.status":
		if e := decode(raw, &struct{}{}); e != nil {
			return nil, e
		}
	case "source.register":
		var v sources.Registration
		if e := decode(raw, &v); e != nil {
			return nil, e
		}
		if e := r.Register(c, v); e != nil {
			return nil, e
		}
	case "source.rebind":
		var v struct {
			Op       string `json:"operation_id"`
			Owner    string `json:"owner_id"`
			ID       string `json:"binding_id"`
			Source   string `json:"source_id"`
			Revision int64  `json:"expected_revision,string"`
		}
		if e := decode(raw, &v); e != nil {
			return nil, e
		}
		change := sources.Change{OperationID: v.Op, Key: sources.Key{Owner: v.Owner, ID: v.ID}, Source: v.Source, Expected: v.Revision}
		if e := r.Rebind(c, change); e != nil {
			return nil, e
		}
		if change.Key == records {
			h.bindingsChanged()
		}
	case "source.refresh":
		var v struct {
			ID string `json:"source_id"`
		}
		if e := decode(raw, &v); e != nil {
			return nil, e
		}
		e := r.Refresh(c, v.ID)
		h.resetStreams()
		if e != nil {
			return nil, e
		}
	case "source.reference":
		// Display-only consumer with an independent binding and no write path.
		var view json.RawMessage
		e := h.withLease(c, reference, func(x context.Context, d *core.Domain, revision int64) error {
			var err error
			view, err = h.readFrom(x, d, revision, actor{name: "deployment"}, raw)
			return err
		})
		return view, e
	default:
		return nil, fault.New("NOT_FOUND", "workspace.source")
	}
	return r.Status(c)
}
