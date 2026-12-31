//go:build fons_data || fons_web

package workspace

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
)

const scope = "deployment:workspace"
const queryID = "example.workspace.get"

func workspaceMigration() storage.Migration {
	return storage.Migration{Owner: "fons.workspace", ID: "0001", SQL: `CREATE TABLE workspace_window_routes(
  app_id TEXT NOT NULL REFERENCES fons_meta(app_id),command_id TEXT NOT NULL,
  window_epoch TEXT NOT NULL,storage_identity TEXT NOT NULL,
  PRIMARY KEY(app_id,command_id,window_epoch), UNIQUE(app_id,command_id,storage_identity)
 );`}
}

// Routes are immutable. A receipt is never guessed from the current binding,
// even after a connection change or an unknown command outcome.
func (h *Host) registerWindow(c context.Context, db storage.Database) error {
	w, e := sqlite.NewControl(db).Window(c, nil, headless.CommandID)
	if e != nil {
		return e
	}
	if w.RetryWindowMS != headless.RetryWindowMS || !storageID.MatchString(w.WindowEpoch) {
		return storage.ErrMigration
	}
	return h.primary.Update(c, func(x context.Context, tx storage.Tx) error {
		store := db.Ownership().StorageIdentity
		if _, e := tx.Exec(x, `INSERT INTO workspace_window_routes(app_id,command_id,window_epoch,storage_identity) VALUES(?,?,?,?) ON CONFLICT DO NOTHING`, db.AppID(), w.CommandID, w.WindowEpoch, store); e != nil {
			return e
		}
		var found string
		if e := tx.QueryRow(x, `SELECT storage_identity FROM workspace_window_routes WHERE app_id=? AND command_id=? AND window_epoch=?`, db.AppID(), w.CommandID, w.WindowEpoch).Scan(&found); e != nil {
			return e
		}
		if found != store {
			return fault.New("CONFLICT", "workspace.route")
		}
		return nil
	})
}

// A fixed trusted business view is captured under the shared Host gate.
// Additional stores contain windows and receipts but no duplicate control
// plane. The commit remains in the original target transaction.
type businessControl struct {
	control.Repository
	revision int64
	identity string
}

func (b businessControl) PutReceipt(ctx context.Context, tx storage.Tx, receipt control.Receipt) error {
	if err := b.Repository.PutReceipt(ctx, tx, receipt); err != nil {
		return err
	}
	if w, ok := tx.(interface{ ReceiptWritten() }); ok {
		w.ReceiptWritten()
	}
	return nil
}

func (b businessControl) View(c context.Context, tx storage.Tx, module, extension string) (control.View, error) {
	if tx != nil && tx.SourceIdentity() != b.identity || module != headless.ModuleID || extension != headless.ExtensionID {
		return control.View{}, invalid("domain")
	}
	return control.View{ModuleID: module, Desired: "enabled", ProviderID: headless.ProviderID, SelectionRevision: 1, ConfigRevision: 1, BindingRevision: b.revision}, nil
}

type actor struct {
	name    string
	edit    bool
	current func() error
}

func (a actor) validate(action string) error {
	if a.name == "" || action == "command" && !a.edit {
		return fault.New("FORBIDDEN", "workspace.action")
	}
	if a.current != nil {
		return a.current()
	}
	return nil
}

// The active binding can select a PostgreSQL database even with SQLite
// control. All attached databases currently use the PostgreSQL driver.
func (h *Host) recordsOnPostgres(d *core.Domain) bool {
	return h.config.Driver == "postgres" || d.Ownership().StorageIdentity != h.config.StorageID
}

func (h *Host) engine(d *core.Domain, revision int64, a actor, replace bool) (*core.Engine, error) {
	repo := businessControl{sqlite.NewControl(d.Borrow()), revision, d.Ownership().StorageIdentity}
	// Every engine belongs to a single call. Notify with the target
	// already validated and authorized by that invocation.
	var committed json.RawMessage
	if replace {
		d = h.recordWriter(d, func() string { return string(committed) })
	}
	// The data build keeps the original plan for an actual SQLite writer.
	var owner core.Command = &headless.Replacement{}
	if hasData && !h.recordsOnPostgres(d) {
		owner = headless.NewCommand()
	}
	e, err := d.Engine(h.recordControl(d, repo), owner, core.Options{
		IdempotencyScope: scope, Queries: headless.Queries(), Repositories: headless.Repositories(),
		Policy: func(c context.Context, action string, target json.RawMessage) error {
			if err := a.validate(action); err != nil {
				return err
			}
			if action == "command" {
				committed = target
			}
			return headless.DeploymentPolicy(c, action, target)
		},
		Checkpoint: func(c context.Context, point string) error {
			if point == "after-commit" && replace {
				h.committed(committed)
			}
			return nil
		},
	})
	if err != nil {
		return nil, err
	}
	e.SetReady(true)
	return e, nil
}
func (h *Host) window(ctx context.Context, a actor) (v core.Window, err error) {
	err = h.active(ctx, func(c context.Context, d *core.Domain, _ int64) error {
		if e := a.validate("command"); e != nil {
			return e
		}
		w, e := sqlite.NewControl(d.Borrow()).Window(c, nil, headless.CommandID)
		if e != nil {
			return e
		}
		v = core.Window{ContractVersion: headless.ContractVersion, WindowEpoch: w.WindowEpoch, NowMS: time.Now().UnixMilli(), RetryWindowMS: w.RetryWindowMS, RetiredBeforeMS: w.RetiredBeforeMS}
		return nil
	})
	return
}
func (h *Host) read(ctx context.Context, a actor, raw json.RawMessage) (value json.RawMessage, err error) {
	err = h.active(ctx, func(c context.Context, d *core.Domain, rev int64) error {
		value, err = h.readFrom(c, d, rev, a, raw)
		return err
	})
	return
}
func (h *Host) readFrom(c context.Context, d *core.Domain, rev int64, a actor, raw json.RawMessage) (value json.RawMessage, err error) {
	e, err := h.engine(d, rev, a, false)
	if err != nil {
		return nil, err
	}
	// Only this built-in projection has fixed SQL on the Web read pool.
	// Queries still use all four loans, including the idle writer.
	if !hasData {
		c = sqlite.ReuseStatements(c)
	}
	value, err = e.Query(c, raw)
	if err != nil && fault.Public(err).Reason == "example.record" {
		// The workspace projection makes first creation observable through
		// subscriptions. F1 continues to return NOT_FOUND for absent records.
		var record struct {
			ID string `json:"record_id"`
		}
		if err = json.Unmarshal(raw, &record); err != nil {
			return nil, err
		}
		value, err = json.Marshal(map[string]string{"record_id": record.ID, "text": "", "revision": "0"})
	}
	return
}
func (h *Host) invoke(ctx context.Context, a actor, op string, raw json.RawMessage) (result core.Result, err error) {
	// Serialize identical operation IDs before planning. Other records may
	// proceed in parallel and still face the owner revision CAS.
	key := sha256.Sum256([]byte(op))
	err = h.active(ctx, func(c context.Context, d *core.Domain, rev int64) error {
		// HTTP has already acquired shared admission. Keep the same order
		// for local calls to avoid a cycle with a queued control change.
		if e := h.locks.acquire(c, key); e != nil {
			return e
		}
		defer h.locks.release(key)
		e, err := h.engine(d, rev, a, true)
		if err != nil {
			return err
		}
		result, err = e.Invoke(h.recordContext(c, d, op), op, raw)
		if err == nil {
			h.cacheCommit(c, d, result.Value)
		}
		if err != nil && fault.Public(err).Code == "COMMIT_UNKNOWN" {
			h.resetStreams()
		}
		return err
	})
	if err != nil {
		return core.Result{}, err
	}
	return
}
func (h *Host) result(ctx context.Context, a actor, op string) (out core.Result, err error) {
	if len(op) != 79 || !storageID.MatchString(op[:32]) {
		return out, invalid("operation")
	}
	err = h.gate.Shared(ctx, func(c context.Context) error {
		if e := a.validate("result"); e != nil {
			return e
		}
		var store string
		e := h.primary.Read(c, func(x context.Context, tx storage.Tx) error {
			args := []any{h.config.App, headless.CommandID, op[:32]}
			err := tx.QueryRow(x, `SELECT storage_identity FROM workspace_window_routes WHERE app_id=? AND command_id=? AND window_epoch=?`, args...).Scan(&store)
			if errors.Is(err, sql.ErrNoRows) && h.config.RecoveryLineage != "" {
				// Historical windows route receipt reads only. Eligibility for a
				// new write is still checked against the current source window.
				return tx.QueryRow(x, `SELECT storage_identity FROM workspace_window_history WHERE app_id=? AND command_id=? AND window_epoch=?`, args...).Scan(&store)
			}
			return err
		})
		if errors.Is(e, sql.ErrNoRows) {
			return fault.New("CONFLICT", "window.unknown")
		}
		if e != nil {
			return e
		}
		d, e := h.domainByIdentity(c, store)
		if e != nil {
			return e
		}
		repo := sqlite.NewControl(d.Borrow())
		r, e := repo.Receipt(c, nil, control.ReceiptKey{CommandID: headless.CommandID, IdempotencyScope: scope, OperationID: op})
		if e != nil {
			return e
		}
		engine, e := h.engine(d, 1, a, false)
		if e != nil {
			return e
		}
		out, e = engine.Result(c, op, r.Target)
		return e
	})
	return
}

// The caller selects a physical source, never a clock or retention cutoff.
// Keep the same admission and fencing checks as a command on that source.
func (h *Host) cleanupRecords(ctx context.Context, id string, clock func() time.Time) (int64, error) {
	if !storageID.MatchString(id) {
		return 0, invalid("identity")
	}
	var n int64
	err := h.gate.Shared(ctx, func(c context.Context) error {
		d, e := h.domainByIdentity(c, id)
		if e != nil {
			return e
		}
		n, e = sqlite.NewControl(d.Borrow()).CleanupReceipts(c, headless.CommandID, clock().UnixMilli())
		return e
	})
	return n, err
}
