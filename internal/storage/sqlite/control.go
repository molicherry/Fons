package sqlite

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
)

//go:embed control_schema.sql
var controlSchema string

func ControlMigrations() []storage.Migration {
	return []storage.Migration{{Owner: "fons.control", ID: "0001", SQL: controlSchema}}
}

// ControlCompatible validates only the existing management schema. Recovery
// must not execute general or business migrations merely to expose diagnostics
// and repair module selections. A bad control schema still needs offline
// maintenance; it cannot safely serve management requests using guessed DDL.
func ControlCompatible(ctx context.Context, db storage.Database) error {
	return controlCompatible(ctx, db, 1)
}

func controlCompatible(ctx context.Context, db storage.Database, schemaVersion int64) error {
	return db.Read(ctx, func(ctx context.Context, tx storage.Tx) error {
		var app string
		var schema int64
		if err := tx.QueryRow(ctx, `SELECT app_id,framework_schema FROM fons_meta WHERE slot=1`).Scan(&app, &schema); err != nil {
			return err
		}
		if app != db.AppID() || schema != schemaVersion {
			return fault.New("UNSUPPORTED_VERSION", "control.schema")
		}
		rows, err := tx.Query(ctx, `SELECT app_id,source_id,migration_id,checksum,state FROM schema_migrations WHERE owner='fons.control' ORDER BY migration_id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		expected := sha256.Sum256([]byte(controlSchema))
		count := 0
		for rows.Next() {
			var recordedApp, source, id, checksum, state string
			if err = rows.Scan(&recordedApp, &source, &id, &checksum, &state); err != nil {
				return err
			}
			if recordedApp != db.AppID() || source != "primary" || id != "0001" || checksum != hex.EncodeToString(expected[:]) || state != "applied" {
				return fault.New("UNSUPPORTED_VERSION", "control.migration")
			}
			count++
		}
		if err = rows.Err(); err != nil {
			return err
		}
		if count != 1 {
			return fault.New("UNSUPPORTED_VERSION", "control.migration")
		}
		return nil
	})
}

type ControlRepository struct{ db storage.Database }

var _ control.Repository = (*ControlRepository)(nil)

func NewControl(db storage.Database) *ControlRepository { return &ControlRepository{db: db} }

func controlID(s string, limit int) bool {
	return len(s) > 0 && len(s) <= limit && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

func validHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func randomControlID() (string, error) {
	b := make([]byte, 16)
	_, err := rand.Read(b)
	return hex.EncodeToString(b), err
}
func millis() int64 { return time.Now().UTC().UnixMilli() }
func missing(err error, reason string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return fault.New("NOT_FOUND", reason)
	}
	return err
}
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (r *ControlRepository) read(ctx context.Context, tx storage.Tx, f func(context.Context, storage.Tx) error) error {
	if tx != nil {
		if tx.SourceIdentity() != r.db.Ownership().StorageIdentity {
			return fault.New("INVALID_ARGUMENT", "transaction.source-mismatch")
		}
		return f(ctx, tx)
	}
	return r.db.Read(ctx, f)
}

func (r *ControlRepository) write(ctx context.Context, f func(context.Context, storage.Tx) error) error {
	return r.db.Write(ctx, r.db.Ownership().HostEpoch, f)
}

func (r *ControlRepository) Seed(ctx context.Context, seed control.Seed) error {
	seen := map[string]bool{}
	for _, m := range seed.Modules {
		if !controlID(m.ID, 255) || !controlID(m.Release, 255) || !controlID(m.ContractVersion, 128) || seen[m.ID] {
			return fault.New("INVALID_ARGUMENT", "module.inventory")
		}
		seen[m.ID] = true
		var config map[string]json.RawMessage
		if len(m.Config) > 0 && (json.Unmarshal(m.Config, &config) != nil || config == nil) {
			return fault.New("INVALID_ARGUMENT", "module.config")
		}
	}
	return r.write(ctx, func(ctx context.Context, tx storage.Tx) error {
		now := millis()
		if _, err := tx.Exec(ctx, `INSERT INTO fons_meta(slot,app_id,framework_schema,created_at) VALUES(1,?,1,?) ON CONFLICT(slot) DO NOTHING`, r.db.AppID(), now); err != nil {
			return err
		}
		var app string
		var version int64
		if err := tx.QueryRow(ctx, `SELECT app_id,framework_schema FROM fons_meta WHERE slot=1`).Scan(&app, &version); err != nil {
			return err
		}
		if app != r.db.AppID() || version != 1 {
			return fault.New("UNSUPPORTED_VERSION", "control.schema")
		}
		rows, err := tx.Query(ctx, `SELECT module_id FROM module_selections WHERE app_id=?`, app)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			if !seen[id] {
				rows.Close()
				return fault.New("UNSUPPORTED_VERSION", "module.inventory-mismatch")
			}
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, m := range seed.Modules {
			config := m.Config
			if len(config) == 0 {
				config = json.RawMessage(`{}`)
			}
			if _, err = tx.Exec(ctx, `INSERT INTO module_configs(app_id,module_id,contract_version,config_json,revision,updated_at) VALUES(?,?,?,?,1,?) ON CONFLICT(app_id,module_id) DO NOTHING`, app, m.ID, m.ContractVersion, string(config), now); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `INSERT INTO module_selections(app_id,module_id,desired,release,revision,updated_at) VALUES(?,?,'enabled',?,1,?) ON CONFLICT(app_id,module_id) DO NOTHING`, app, m.ID, m.Release, now); err != nil {
				return err
			}
			var release, contract string
			if err = tx.QueryRow(ctx, `SELECT s.release,c.contract_version FROM module_selections s JOIN module_configs c ON c.app_id=s.app_id AND c.module_id=s.module_id WHERE s.app_id=? AND s.module_id=?`, app, m.ID).Scan(&release, &contract); err != nil {
				return err
			}
			if release != m.Release || contract != m.ContractVersion {
				return fault.New("UNSUPPORTED_VERSION", "module.release-mismatch")
			}
		}
		for _, b := range seed.Bindings {
			if !controlID(b.ID, 255) || !controlID(b.ProviderID, 255) || !controlID(b.ContractVersion, 128) {
				return fault.New("INVALID_ARGUMENT", "binding.inventory")
			}
			if _, err = tx.Exec(ctx, `INSERT INTO extension_bindings(app_id,extension_id,contract_version,provider_id,revision,updated_at) VALUES(?,?,?,?,1,?) ON CONFLICT(app_id,extension_id) DO NOTHING`, app, b.ID, b.ContractVersion, b.ProviderID, now); err != nil {
				return err
			}
			var contract, provider string
			if err = tx.QueryRow(ctx, `SELECT contract_version,provider_id FROM extension_bindings WHERE app_id=? AND extension_id=?`, app, b.ID).Scan(&contract, &provider); err != nil {
				return err
			}
			if contract != b.ContractVersion || provider != b.ProviderID {
				return fault.New("UNSUPPORTED_VERSION", "binding.inventory-mismatch")
			}
		}
		for _, w := range seed.Windows {
			if !controlID(w.CommandID, 255) || w.RetryWindowMS <= 0 {
				return fault.New("INVALID_ARGUMENT", "window.inventory")
			}
			epoch, err := randomControlID()
			if err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `INSERT INTO fons_idempotency_windows(app_id,command_id,window_epoch,retry_window_ms,retired_before) VALUES(?,?,?,?,0) ON CONFLICT(app_id,command_id) DO NOTHING`, app, w.CommandID, epoch, w.RetryWindowMS); err != nil {
				return err
			}
			var retry int64
			if err = tx.QueryRow(ctx, `SELECT retry_window_ms FROM fons_idempotency_windows WHERE app_id=? AND command_id=?`, app, w.CommandID).Scan(&retry); err != nil {
				return err
			}
			if retry != w.RetryWindowMS {
				return fault.New("UNSUPPORTED_VERSION", "window.retry-window-mismatch")
			}
		}
		return nil
	})
}

func (r *ControlRepository) Modules(ctx context.Context) ([]control.Module, error) {
	result := []control.Module{}
	err := r.db.Read(ctx, func(ctx context.Context, tx storage.Tx) error {
		rows, err := tx.Query(ctx, `SELECT s.module_id,s.desired,s.release,s.revision,c.revision,c.contract_version,c.config_json,o.host_epoch,o.generation,o.state,o.applied_selection_revision,o.applied_config_revision,o.error_code,o.updated_at FROM module_selections s JOIN module_configs c ON c.app_id=s.app_id AND c.module_id=s.module_id LEFT JOIN module_observations o ON o.app_id=s.app_id AND o.module_id=s.module_id WHERE s.app_id=? ORDER BY s.module_id`, r.db.AppID())
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var m control.Module
			var config string
			var epoch, generation, state, code sql.NullString
			var sel, conf, updated sql.NullInt64
			if err = rows.Scan(&m.ID, &m.Desired, &m.Release, &m.Revision, &m.ConfigRevision, &m.ContractVersion, &config, &epoch, &generation, &state, &sel, &conf, &code, &updated); err != nil {
				return err
			}
			m.Config = json.RawMessage(config)
			if epoch.Valid {
				m.Observation = &control.Observation{ModuleID: m.ID, HostEpoch: epoch.String, Generation: generation.String, State: state.String, SelectionRevision: sel.Int64, ConfigRevision: conf.Int64, ErrorCode: code.String, UpdatedAt: updated.Int64}
			}
			result = append(result, m)
		}
		return rows.Err()
	})
	return result, err
}

func (r *ControlRepository) View(ctx context.Context, tx storage.Tx, moduleID, extensionID string) (control.View, error) {
	var v control.View
	err := r.read(ctx, tx, func(ctx context.Context, tx storage.Tx) error {
		return missing(tx.QueryRow(ctx, `SELECT s.module_id,s.desired,s.revision,c.revision,b.revision,b.provider_id FROM module_selections s JOIN module_configs c ON c.app_id=s.app_id AND c.module_id=s.module_id JOIN extension_bindings b ON b.app_id=s.app_id AND b.extension_id=? WHERE s.app_id=? AND s.module_id=?`, extensionID, r.db.AppID(), moduleID).Scan(&v.ModuleID, &v.Desired, &v.SelectionRevision, &v.ConfigRevision, &v.BindingRevision, &v.ProviderID), "module.view")
	})
	return v, err
}

func (r *ControlRepository) Observe(ctx context.Context, o control.Observation) error {
	states := map[string]bool{"preparing": true, "ready": true, "draining": true, "stopped": true, "blocked": true, "failed": true, "needs-restart": true}
	if !controlID(o.ModuleID, 255) || !controlID(o.Generation, 128) || !states[o.State] || o.SelectionRevision < 0 || o.ConfigRevision < 0 {
		return fault.New("INVALID_ARGUMENT", "observation.invalid")
	}
	if o.HostEpoch != r.db.Ownership().HostEpoch {
		return fault.New("OWNERSHIP_LOST", "observation.epoch")
	}
	return r.write(ctx, func(ctx context.Context, tx storage.Tx) error {
		var epoch, generation string
		var previousSelection, previousConfig int64
		err := tx.QueryRow(ctx, `SELECT host_epoch,generation,applied_selection_revision,applied_config_revision FROM module_observations WHERE app_id=? AND module_id=?`, r.db.AppID(), o.ModuleID).Scan(&epoch, &generation, &previousSelection, &previousConfig)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && epoch == o.HostEpoch && generation != o.Generation && generation != o.ExpectedGeneration {
			return fault.New("STALE_PLAN", "observation.generation")
		}
		if err == nil && epoch == o.HostEpoch && generation == o.Generation && (o.SelectionRevision < previousSelection || o.ConfigRevision < previousConfig) {
			return fault.New("STALE_PLAN", "observation.revision")
		}
		if o.State == "ready" {
			var desired string
			var selection, config int64
			if err = tx.QueryRow(ctx, `SELECT s.desired,s.revision,c.revision FROM module_selections s JOIN module_configs c ON c.app_id=s.app_id AND c.module_id=s.module_id WHERE s.app_id=? AND s.module_id=?`, r.db.AppID(), o.ModuleID).Scan(&desired, &selection, &config); err != nil {
				return missing(err, "module.missing")
			}
			if desired != "enabled" || selection != o.SelectionRevision || config != o.ConfigRevision {
				return fault.New("STALE_PLAN", "observation.selection")
			}
		}
		now := millis()
		_, err = tx.Exec(ctx, `INSERT INTO module_observations(app_id,module_id,host_epoch,generation,state,applied_selection_revision,applied_config_revision,error_code,updated_at) VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(app_id,module_id) DO UPDATE SET host_epoch=excluded.host_epoch,generation=excluded.generation,state=excluded.state,applied_selection_revision=excluded.applied_selection_revision,applied_config_revision=excluded.applied_config_revision,error_code=excluded.error_code,updated_at=excluded.updated_at`, r.db.AppID(), o.ModuleID, o.HostEpoch, o.Generation, o.State, o.SelectionRevision, o.ConfigRevision, nullable(o.ErrorCode), now)
		return err
	})
}

func validateChange(c control.ModuleChange) error {
	if !controlID(c.OperationID, 128) || !controlID(c.ModuleID, 255) || !validHex(c.Digest, 64) || (c.Desired != "enabled" && c.Desired != "disabled") || c.ExpectedRevision <= 0 || c.ExpectedRevision == math.MaxInt64 || len(c.Cascade) > 64 {
		return fault.New("INVALID_ARGUMENT", "module.change")
	}
	seen := map[string]bool{}
	for _, s := range c.Cascade {
		if !controlID(s.ModuleID, 255) || s.Revision <= 0 || s.Revision == math.MaxInt64 || seen[s.ModuleID] {
			return fault.New("INVALID_ARGUMENT", "module.cascade")
		}
		if s.ModuleID == c.ModuleID && s.Revision != c.ExpectedRevision {
			return fault.New("INVALID_ARGUMENT", "module.cascade")
		}
		seen[s.ModuleID] = true
	}
	return nil
}

func scanOperation(row storage.Row) (control.Operation, error) {
	var o control.Operation
	var target string
	var code sql.NullString
	err := row.Scan(&o.OperationID, &o.Kind, &o.TargetID, &o.Digest, &o.ExpectedRevision, &o.State, &o.Step, &target, &code, &o.CreatedAt, &o.UpdatedAt)
	o.Target = json.RawMessage(target)
	o.ErrorCode = code.String
	o.Effective = o.State == "succeeded"
	return o, missing(err, "operation.missing")
}

const operationColumns = `operation_id,kind,target_id,request_digest,expected_revision,state,step,target_json,last_error_code,created_at,updated_at`

func (r *ControlRepository) operation(ctx context.Context, tx storage.Tx, id string) (control.Operation, error) {
	return scanOperation(tx.QueryRow(ctx, `SELECT `+operationColumns+` FROM runtime_operations WHERE app_id=? AND operation_id=?`, r.db.AppID(), id))
}

func (r *ControlRepository) StageModuleChange(ctx context.Context, c control.ModuleChange) (control.Operation, bool, error) {
	var out control.Operation
	created := false
	if err := validateChange(c); err != nil {
		return out, false, err
	}
	err := r.write(ctx, func(ctx context.Context, tx storage.Tx) error {
		old, err := r.operation(ctx, tx, c.OperationID)
		if err == nil {
			if old.Digest != c.Digest || old.Kind != "module.set" || old.TargetID != c.ModuleID {
				return fault.New("CONFLICT", "operation.digest")
			}
			out = old
			return nil
		}
		if fault.Public(err).Code != "NOT_FOUND" {
			return err
		}
		var revision int64
		if err = tx.QueryRow(ctx, `SELECT revision FROM module_selections WHERE app_id=? AND module_id=?`, r.db.AppID(), c.ModuleID).Scan(&revision); err != nil {
			return missing(err, "module.missing")
		}
		if revision != c.ExpectedRevision {
			return fault.New("CONFLICT", "module.revision")
		}
		target, err := json.Marshal(c)
		if err != nil {
			return err
		}
		now := millis()
		if _, err = tx.Exec(ctx, `INSERT INTO runtime_operations(app_id,operation_id,kind,target_id,request_digest,expected_revision,state,step,target_json,last_error_code,created_at,updated_at) VALUES(?,?,'module.set',?,?,?,'staged','accepted',?,NULL,?,?)`, r.db.AppID(), c.OperationID, c.ModuleID, c.Digest, c.ExpectedRevision, string(target), now, now); err != nil {
			return err
		}
		out, err = r.operation(ctx, tx, c.OperationID)
		created = err == nil
		return err
	})
	return out, created, err
}

// StageMaintenance durably registers a store maintenance request. target names
// the owner in the primary transaction domain; the Host validates the supplied
// owner against the immutable migration inventory before calling this method.
func (r *ControlRepository) StageMaintenance(ctx context.Context, id, kind, target, digest string) (control.Operation, bool, error) {
	var out control.Operation
	created := false
	if !controlID(id, 128) || !controlID(target, 255) || !validHex(digest, 64) || (kind != "database.migrate" && kind != "database.backup") {
		return out, false, fault.New("INVALID_ARGUMENT", "maintenance.request")
	}
	err := r.write(ctx, func(ctx context.Context, tx storage.Tx) error {
		old, err := r.operation(ctx, tx, id)
		if err == nil {
			if old.Digest != digest || old.Kind != kind || old.TargetID != target {
				return fault.New("CONFLICT", "operation.digest")
			}
			out = old
			return nil
		}
		if fault.Public(err).Code != "NOT_FOUND" {
			return err
		}
		encoded, err := json.Marshal(map[string]string{"source_id": "primary", "owner": target})
		if err != nil {
			return err
		}
		now := millis()
		_, err = tx.Exec(ctx, `INSERT INTO runtime_operations(app_id,operation_id,kind,target_id,request_digest,expected_revision,state,step,target_json,last_error_code,created_at,updated_at) VALUES(?,?,?,?,?,0,'staged','accepted',?,NULL,?,?)`, r.db.AppID(), id, kind, target, digest, string(encoded), now, now)
		if err != nil {
			return err
		}
		out, err = r.operation(ctx, tx, id)
		created = err == nil
		return err
	})
	return out, created, err
}

func (r *ControlRepository) ApplyModuleChange(ctx context.Context, c control.ModuleChange) (control.Operation, error) {
	var out control.Operation
	if err := validateChange(c); err != nil {
		return out, err
	}
	err := r.write(ctx, func(ctx context.Context, tx storage.Tx) error {
		o, err := r.operation(ctx, tx, c.OperationID)
		if err != nil {
			return err
		}
		if o.Digest != c.Digest {
			return fault.New("CONFLICT", "operation.digest")
		}
		// Compare the stored normalized target too: a caller cannot reuse a digest
		// to apply another selection through the internal repository interface.
		encoded, err := json.Marshal(c)
		if err != nil {
			return err
		}
		if string(o.Target) != string(encoded) {
			return fault.New("CONFLICT", "operation.target")
		}
		if o.State == "succeeded" || o.State == "failed" || moduleDesiredCommitted(o.Step) {
			out = o
			return nil
		}
		changes := map[string]int64{c.ModuleID: c.ExpectedRevision}
		for _, s := range c.Cascade {
			changes[s.ModuleID] = s.Revision
		}
		ids := make([]string, 0, len(changes))
		for id := range changes {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		now := millis()
		for _, id := range ids {
			res, err := tx.Exec(ctx, `UPDATE module_selections SET desired=?,revision=revision+1,updated_at=? WHERE app_id=? AND module_id=? AND revision=? AND revision<?`, c.Desired, now, r.db.AppID(), id, changes[id], int64(math.MaxInt64))
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n != 1 {
				return fault.New("CONFLICT", "module.revision")
			}
		}
		if _, err = tx.Exec(ctx, `UPDATE runtime_operations SET state='running',step='desired-committed',updated_at=? WHERE app_id=? AND operation_id=?`, now, r.db.AppID(), c.OperationID); err != nil {
			return err
		}
		out, err = r.operation(ctx, tx, c.OperationID)
		return err
	})
	return out, err
}

// These are deliberately exact markers, rather than an arbitrary prefix. Only
// ApplyModuleChange establishes the first marker in the same transaction as CAS.
// FinishOperation may preserve that evidence while runtime installation waits.
func moduleDesiredCommitted(step string) bool {
	return step == "desired-committed" || step == "desired-committed/runtime-unconfirmed"
}

func (r *ControlRepository) FinishOperation(ctx context.Context, id, state, step, code string) (control.Operation, error) {
	var out control.Operation
	states := map[string]bool{"running": true, "succeeded": true, "failed": true, "pending-reconcile": true}
	if !controlID(id, 128) || !states[state] || !controlID(step, 255) {
		return out, fault.New("INVALID_ARGUMENT", "operation.state")
	}
	err := r.write(ctx, func(ctx context.Context, tx storage.Tx) error {
		old, err := r.operation(ctx, tx, id)
		if err != nil {
			return err
		}
		if old.State == "succeeded" || old.State == "failed" {
			if old.State != state {
				return fault.New("CONFLICT", "operation.terminal")
			}
			out = old
			return nil
		}
		if old.Kind == "module.set" {
			committed := moduleDesiredCommitted(old.Step)
			if state == "succeeded" && !committed {
				return fault.New("INVALID_ARGUMENT", "operation.not-applied")
			}
			if strings.HasPrefix(step, "desired-committed") && !moduleDesiredCommitted(step) {
				return fault.New("INVALID_ARGUMENT", "operation.step")
			}
			if moduleDesiredCommitted(step) && !committed {
				return fault.New("INVALID_ARGUMENT", "operation.not-applied")
			}
			if committed && (state == "running" || state == "pending-reconcile") && !moduleDesiredCommitted(step) {
				return fault.New("INVALID_ARGUMENT", "operation.commit-evidence")
			}
		}
		if _, err = tx.Exec(ctx, `UPDATE runtime_operations SET state=?,step=?,last_error_code=?,updated_at=? WHERE app_id=? AND operation_id=?`, state, step, nullable(code), millis(), r.db.AppID(), id); err != nil {
			return err
		}
		out, err = r.operation(ctx, tx, id)
		return err
	})
	return out, err
}

func (r *ControlRepository) Operation(ctx context.Context, id string) (control.Operation, error) {
	var o control.Operation
	err := r.db.Read(ctx, func(ctx context.Context, tx storage.Tx) error {
		var err error
		o, err = r.operation(ctx, tx, id)
		return err
	})
	return o, err
}

func (r *ControlRepository) PendingOperations(ctx context.Context) ([]control.Operation, error) {
	out := []control.Operation{}
	err := r.db.Read(ctx, func(ctx context.Context, tx storage.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+operationColumns+` FROM runtime_operations WHERE app_id=? AND state IN ('staged','running','pending-reconcile') ORDER BY created_at,operation_id`, r.db.AppID())
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			o, err := scanOperation(rows)
			if err != nil {
				return err
			}
			out = append(out, o)
		}
		return rows.Err()
	})
	return out, err
}

func (r *ControlRepository) Window(ctx context.Context, tx storage.Tx, command string) (control.Window, error) {
	var w control.Window
	err := r.read(ctx, tx, func(ctx context.Context, tx storage.Tx) error {
		return missing(tx.QueryRow(ctx, `SELECT command_id,window_epoch,retry_window_ms,retired_before FROM fons_idempotency_windows WHERE app_id=? AND command_id=?`, r.db.AppID(), command).Scan(&w.CommandID, &w.WindowEpoch, &w.RetryWindowMS, &w.RetiredBeforeMS), "window.missing")
	})
	return w, err
}

func (r *ControlRepository) Receipt(ctx context.Context, tx storage.Tx, key control.ReceiptKey) (control.Receipt, error) {
	o := control.Receipt{Key: key}
	err := r.read(ctx, tx, func(ctx context.Context, tx storage.Tx) error {
		var target, result string
		var code sql.NullString
		err := tx.QueryRow(ctx, `SELECT issued_at,window_epoch,contract_version,request_digest,target_scope_json,outcome,result_contract,result_json,error_code,host_epoch,source_generation,committed_at,retain_until FROM fons_command_receipts WHERE app_id=? AND command_id=? AND idempotency_scope=? AND operation_id=?`, r.db.AppID(), key.CommandID, key.IdempotencyScope, key.OperationID).Scan(&o.IssuedAt, &o.WindowEpoch, &o.ContractVersion, &o.Digest, &target, &o.Outcome, &o.ResultContract, &result, &code, &o.HostEpoch, &o.SourceGeneration, &o.CommittedAt, &o.RetainUntil)
		o.Target = json.RawMessage(target)
		o.Result = json.RawMessage(result)
		o.ErrorCode = code.String
		return missing(err, "receipt.missing")
	})
	return o, err
}

func (r *ControlRepository) PutReceipt(ctx context.Context, tx storage.Tx, o control.Receipt) error {
	if tx == nil || tx.SourceIdentity() != r.db.Ownership().StorageIdentity {
		return fault.New("INVALID_ARGUMENT", "transaction.source-mismatch")
	}
	if !controlID(o.Key.CommandID, 255) || !controlID(o.Key.IdempotencyScope, 255) || len(o.Key.OperationID) != 79 || !validHex(o.WindowEpoch, 32) || !validHex(o.Digest, 64) || o.IssuedAt < 0 || o.RetainUntil <= o.IssuedAt || !json.Valid(o.Target) || !json.Valid(o.Result) || (o.Outcome != "succeeded" && o.Outcome != "rejected") || (o.Outcome == "succeeded" && o.ErrorCode != "") || (o.Outcome == "rejected" && o.ErrorCode == "") {
		return fault.New("INVALID_ARGUMENT", "receipt.invalid")
	}
	if o.HostEpoch != r.db.Ownership().HostEpoch {
		return fault.New("OWNERSHIP_LOST", "receipt.epoch")
	}
	old, err := r.Receipt(ctx, tx, o.Key)
	if err == nil {
		if old.Digest != o.Digest {
			return fault.New("CONFLICT", "receipt.digest")
		}
		return fault.New("CONFLICT", "receipt.immutable")
	}
	if fault.Public(err).Code != "NOT_FOUND" {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO fons_command_receipts(app_id,command_id,idempotency_scope,operation_id,issued_at,window_epoch,contract_version,request_digest,target_scope_json,outcome,result_contract,result_json,error_code,host_epoch,source_generation,committed_at,retain_until) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, r.db.AppID(), o.Key.CommandID, o.Key.IdempotencyScope, o.Key.OperationID, o.IssuedAt, o.WindowEpoch, o.ContractVersion, o.Digest, string(o.Target), o.Outcome, o.ResultContract, string(o.Result), nullable(o.ErrorCode), o.HostEpoch, o.SourceGeneration, o.CommittedAt, o.RetainUntil)
	return err
}

func (r *ControlRepository) CleanupReceipts(ctx context.Context, command string, now int64) (int64, error) {
	var removed int64
	if now < 0 {
		return 0, fault.New("INVALID_ARGUMENT", "cleanup.time")
	}
	err := r.write(ctx, func(ctx context.Context, tx storage.Tx) error {
		w, err := r.Window(ctx, tx, command)
		if err != nil {
			return err
		}
		watermark := now - w.RetryWindowMS
		if watermark < 0 {
			watermark = 0
		}
		if watermark < w.RetiredBeforeMS {
			watermark = w.RetiredBeforeMS
		}
		if _, err = tx.Exec(ctx, `UPDATE fons_idempotency_windows SET retired_before=? WHERE app_id=? AND command_id=? AND retired_before=?`, watermark, r.db.AppID(), command, w.RetiredBeforeMS); err != nil {
			return err
		}
		res, err := tx.Exec(ctx, `DELETE FROM fons_command_receipts WHERE app_id=? AND command_id=? AND issued_at<? AND retain_until<?`, r.db.AppID(), command, watermark, now)
		if err != nil {
			return err
		}
		removed, err = res.RowsAffected()
		return err
	})
	return removed, err
}
