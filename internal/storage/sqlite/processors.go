//go:build fons_wasm

package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/storage"
)

//go:embed processors.sql
var processorSQL string

type processorRepository struct {
	*ControlRepository
	extension control.BindingSeed
}

func ProcessorMigrations(base []storage.Migration) []storage.Migration {
	return append(base, storage.Migration{Owner: "fons.processors", ID: "0001", SQL: processorSQL})
}

// OpenProcessors requires the physical slot and closed Host admission. Before
// changing an existing F1 database, verify its entire migration inventory,
// binary release and original binding. Recovery performs no DDL.
func OpenProcessors(ctx context.Context, db storage.Database, base []storage.Migration, seed control.Seed, recovery bool) (control.ProcessorRepository, error) {
	if len(seed.Bindings) != 1 {
		return nil, fault.New("INVALID_ARGUMENT", "plugin.extension")
	}
	r := &processorRepository{NewControl(db), seed.Bindings[0]}
	var version int64
	err := db.Read(ctx, func(ctx context.Context, tx storage.Tx) error {
		return tx.QueryRow(ctx, "SELECT framework_schema FROM fons_meta WHERE slot=1 AND app_id=?", db.AppID()).Scan(&version)
	})
	if err != nil {
		return nil, err
	}
	if recovery || version == 2 {
		if err = controlCompatible(ctx, db, 2); err != nil {
			return nil, err
		}
		hash := sha256.Sum256([]byte(processorSQL))
		err = db.Read(ctx, func(ctx context.Context, tx storage.Tx) error {
			var total, matching int
			if err := tx.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE app_id=? AND source_id='primary' AND migration_id='0001' AND state='applied' AND checksum=?)
				FROM schema_migrations WHERE owner='fons.processors'`, db.AppID(), hex.EncodeToString(hash[:])).Scan(&total, &matching); err != nil {
				return err
			}
			if total != 1 || matching != 1 {
				return fault.New("UNSUPPORTED_VERSION", "plugin.schema")
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	} else if err = ControlCompatible(ctx, db); err != nil {
		return nil, err
	}
	if err = r.checkInventory(ctx, seed, version); err != nil {
		return nil, err
	}
	if recovery {
		return r, nil
	}
	// Verify the entire inventory in a single migration pass. A rolled-back
	// upgrade has a failed fons.processors row that F1 alone cannot recognize.
	inventory := ProcessorMigrations(base)
	if err = db.Migrate(ctx, db.Ownership().HostEpoch, inventory); err != nil {
		return nil, err
	}
	return r, nil
}

// Initialization belongs to the F1 bootstrap. Do not recreate a missing
// binding, window or module selection during upgrade or restart.
func (r *processorRepository) checkInventory(ctx context.Context, seed control.Seed, version int64) error {
	return r.db.Read(ctx, func(ctx context.Context, tx storage.Tx) error {
		app := r.db.AppID()
		var count int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM module_selections WHERE app_id=?", app).Scan(&count); err != nil {
			return err
		}
		if count != len(seed.Modules) {
			return fault.New("UNSUPPORTED_VERSION", "module.inventory-mismatch")
		}
		for _, m := range seed.Modules {
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM module_selections s JOIN module_configs c USING(app_id,module_id)
				WHERE s.app_id=? AND s.module_id=? AND s.release=? AND c.contract_version=?`, app, m.ID, m.Release, m.ContractVersion).Scan(&count); err != nil {
				return err
			}
			if count != 1 {
				return fault.New("UNSUPPORTED_VERSION", "module.release-mismatch")
			}
		}
		for _, w := range seed.Windows {
			window, err := r.Window(ctx, tx, w.CommandID)
			if err != nil {
				return err
			}
			if window.RetryWindowMS != w.RetryWindowMS {
				return fault.New("UNSUPPORTED_VERSION", "window.retry-window-mismatch")
			}
		}
		if version == 1 {
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM extension_bindings
				WHERE app_id=? AND extension_id=? AND contract_version=? AND provider_id=?`,
				app, r.extension.ID, r.extension.ContractVersion, r.extension.ProviderID).Scan(&count); err != nil {
				return err
			}
			if count != 1 {
				return fault.New("UNSUPPORTED_VERSION", "binding.inventory-mismatch")
			}
		}
		return nil
	})
}

func (r *processorRepository) View(ctx context.Context, tx storage.Tx, module, extension string) (control.View, error) {
	var v control.View
	err := r.read(ctx, tx, func(ctx context.Context, tx storage.Tx) error {
		return missing(tx.QueryRow(ctx, `SELECT s.module_id,s.desired,s.revision,c.revision,b.revision
			FROM module_selections s JOIN module_configs c USING(app_id,module_id)
			JOIN extension_bindings b ON b.app_id=s.app_id AND b.extension_id=?
			WHERE s.app_id=? AND s.module_id=? AND b.contract_version=?`, extension, r.db.AppID(), module, r.extension.ContractVersion).
			Scan(&v.ModuleID, &v.Desired, &v.SelectionRevision, &v.ConfigRevision, &v.BindingRevision), "module.view")
	})
	return v, err
}

// Registry reads one immutable snapshot, including revision dimensions not
// represented in the F1 module view. A missing grant or configuration row is
// corruption, never an implicit authorization default.
func (r *processorRepository) Registry(ctx context.Context, tx storage.Tx) (control.Registry, error) {
	var state control.Registry
	err := r.read(ctx, tx, func(ctx context.Context, tx storage.Tx) error {
		return readRegistry(ctx, tx, r.db.AppID(), r.extension, &state)
	})
	return state, err
}

func readRegistry(ctx context.Context, tx storage.Tx, app string, extension control.BindingSeed, state *control.Registry) error {
	state.Plugins = make(map[string]control.Plugin)
	b := &state.Binding
	if err := tx.QueryRow(ctx, `SELECT extension_id,contract_version,mode,revision FROM extension_bindings WHERE app_id=? AND extension_id=?`, app, extension.ID).Scan(&b.ExtensionID, &b.Version, &b.Mode, &b.Revision); err != nil {
		return err
	}
	if b.Version != extension.ContractVersion {
		return fault.New("UNSUPPORTED_VERSION", "binding.contract")
	}
	rows, err := tx.Query(ctx, `SELECT position,provider_id FROM extension_binding_members WHERE app_id=? AND extension_id=? ORDER BY position`, app, b.ExtensionID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var pos int
		var id string
		if err = rows.Scan(&pos, &id); err != nil {
			return err
		}
		if pos != len(b.Providers) || pos >= 8 {
			return fault.New("NOT_READY", "binding.positions")
		}
		b.Providers = append(b.Providers, id)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	plugins, err := tx.Query(ctx, `SELECT a.plugin_id,a.desired,a.selected_release,a.revision,c.contract_version,c.config_json,c.revision,g.grants_json,g.revision
			FROM plugin_activations a LEFT JOIN plugin_configs c USING(app_id,plugin_id)
			LEFT JOIN capability_grants g USING(app_id,plugin_id) WHERE a.app_id=? ORDER BY a.plugin_id LIMIT 9`, app)
	if err != nil {
		return err
	}
	defer plugins.Close()
	for plugins.Next() {
		var p control.Plugin
		var config, grants, contract string
		if err = plugins.Scan(&p.ID, &p.Desired, &p.Release, &p.Revision, &contract, &config, &p.ConfigRevision, &grants, &p.GrantRevision); err != nil {
			return err
		}
		if contract != b.Version || len(state.Plugins) >= 8 || len(config) > 2048 || len(grants) > 65536 || jsonwire.StrictDecode([]byte(grants), &p.Grants) != nil {
			return fault.New("NOT_READY", "plugin.inventory")
		}
		p.Config = json.RawMessage(config)
		state.Plugins[p.ID] = p
	}
	return plugins.Err()
}

func (r *processorRepository) Releases(ctx context.Context) ([]control.Release, error) {
	var out []control.Release
	err := r.db.Read(ctx, func(ctx context.Context, tx storage.Tx) error {
		return readReleases(ctx, tx, r.db.AppID(), &out)
	})
	return out, err
}

func readReleases(ctx context.Context, tx storage.Tx, app string, releases *[]control.Release) error {
	out := []control.Release{}
	rows, err := tx.Query(ctx, `SELECT plugin_id,release,version,manifest_json,integrity_json FROM plugin_releases WHERE app_id=? ORDER BY plugin_id,release LIMIT 33`, app)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var rel control.Release
		if err = rows.Scan(&rel.PluginID, &rel.Release, &rel.Version, &rel.Manifest, &rel.Integrity); err != nil {
			return err
		}
		if len(rel.Manifest) > 65536 || len(rel.Integrity) > 65536 || len(out) >= 32 {
			return fault.New("RESOURCE_EXHAUSTED", "plugin.release-limit")
		}
		out = append(out, rel)
	}
	*releases = out
	return rows.Err()
}

// ReadProcessorSnapshot reuses the live registry decoders for an already
// pinned maintenance connection. It neither claims ownership nor runs DDL.
func ReadProcessorSnapshot(ctx context.Context, conn *sql.Conn, app string, extension control.BindingSeed) (control.Registry, []control.Release, error) {
	tx := &transaction{conn: conn, readOnly: true}
	tx.active.Store(true)
	defer tx.finish()
	var state control.Registry
	var releases []control.Release
	err := readRegistry(ctx, tx, app, extension, &state)
	if err == nil {
		err = readReleases(ctx, tx, app, &releases)
	}
	return state, releases, err
}

func changedOne(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fault.New("CONFLICT", "plugin.revision")
	}
	return nil
}

func (r *processorRepository) StagePlugin(ctx context.Context, c control.PluginChange) error {
	return r.write(ctx, func(ctx context.Context, tx storage.Tx) error {
		if _, err := r.operation(ctx, tx, c.OperationID); err == nil {
			return fault.New("CONFLICT", "operation.digest")
		} else if fault.Public(err).Code != "NOT_FOUND" {
			return err
		}
		now := millis()
		target, _ := json.Marshal(map[string]string{"target": c.Target})
		if c.Switch != nil {
			target, _ = json.Marshal(c.Switch)
		}
		_, err := tx.Exec(ctx, `INSERT INTO runtime_operations(app_id,operation_id,kind,target_id,request_digest,expected_revision,state,step,target_json,last_error_code,created_at,updated_at)
			VALUES(?,?,?,?,?,?,'staged','accepted',?,NULL,?,?)`, r.db.AppID(), c.OperationID, "plugin."+c.Action, c.Target, c.Digest, c.Expected, string(target), now, now)
		return err
	})
}

func (r *processorRepository) install(ctx context.Context, tx storage.Tx, rel control.Release) error {
	app, now := r.db.AppID(), millis()
	var manifest, integrity string
	err := tx.QueryRow(ctx, `SELECT manifest_json,integrity_json FROM plugin_releases WHERE app_id=? AND plugin_id=? AND release=?`, app, rel.PluginID, rel.Release).Scan(&manifest, &integrity)
	if err == nil {
		if manifest != rel.Manifest || integrity != rel.Integrity {
			return fault.New("CONFLICT", "plugin.immutable")
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO plugin_releases(app_id,plugin_id,release,version,manifest_json,integrity_json,artifact_ref,source_policy_ref,published_at)
		VALUES(?,?,?,?,?,?,?,'local-pinned',?)`, app, rel.PluginID, rel.Release, rel.Version, rel.Manifest, rel.Integrity, rel.Release[7:], now); err != nil {
		return err
	}
	res, err := tx.Exec(ctx, `INSERT INTO plugin_activations VALUES(?,?,'disabled',?,1,?) ON CONFLICT(app_id,plugin_id) DO NOTHING`, app, rel.PluginID, rel.Release, now)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO plugin_configs VALUES(?,?,?,'{}',1,?)`, app, rel.PluginID, r.extension.ContractVersion, now); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO capability_grants VALUES(?,?,1,'[]',?)`, app, rel.PluginID, now)
	return err
}

func (r *processorRepository) ApplyPlugin(ctx context.Context, c control.PluginChange, next control.Registry) error {
	return r.write(ctx, func(ctx context.Context, tx storage.Tx) error {
		app, now := r.db.AppID(), millis()
		p := next.Plugins[c.Target]
		var err error
		switch c.Action {
		case "install":
			if c.Release == nil || c.Release.PluginID != c.Target || len(c.Release.Release) != 71 {
				return fault.New("INVALID_ARGUMENT", "plugin.release")
			}
			err = r.install(ctx, tx, *c.Release)
		case "upgrade", "rollback":
			s := c.Switch
			if s == nil || s.PluginID != c.Target || s.To != p.Release || s.From == p.Release || p.Desired != "enabled" {
				return fault.New("INVALID_ARGUMENT", "plugin.switch")
			}
			if c.Action == "rollback" {
				old, e := r.operation(ctx, tx, s.UpgradeID)
				if e != nil {
					return e
				}
				var upgrade control.ReleaseSwitch
				if old.Kind != "plugin.upgrade" || !old.Effective || old.TargetID != c.Target ||
					jsonwire.StrictDecode(old.Target, &upgrade) != nil || upgrade.PluginID != c.Target ||
					upgrade.From != s.To || upgrade.To != s.From || upgrade.UpgradeID != "" {
					return fault.New("CONFLICT", "plugin.rollback-source")
				}
			}
			err = changedOne(tx.Exec(ctx, `UPDATE plugin_activations SET selected_release=?,revision=revision+1,updated_at=?
				WHERE app_id=? AND plugin_id=? AND revision=? AND desired='enabled' AND selected_release=?`, p.Release, now, app, c.Target, c.Expected, s.From))
		case "activate", "disable":
			err = changedOne(tx.Exec(ctx, `UPDATE plugin_activations SET desired=?,selected_release=?,revision=revision+1,updated_at=? WHERE app_id=? AND plugin_id=? AND revision=?`, p.Desired, p.Release, now, app, c.Target, c.Expected))
		case "grant":
			grants, e := json.Marshal(p.Grants)
			if e != nil {
				return e
			}
			err = changedOne(tx.Exec(ctx, `UPDATE capability_grants SET grants_json=?,revision=revision+1,updated_at=? WHERE app_id=? AND plugin_id=? AND revision=?`, string(grants), now, app, c.Target, c.Expected))
		case "configure":
			err = changedOne(tx.Exec(ctx, `UPDATE plugin_configs SET config_json=?,revision=revision+1,updated_at=? WHERE app_id=? AND plugin_id=? AND revision=?`, string(p.Config), now, app, c.Target, c.Expected))
		case "bind":
			b := next.Binding
			err = changedOne(tx.Exec(ctx, `UPDATE extension_bindings SET mode=?,revision=revision+1,updated_at=? WHERE app_id=? AND extension_id=? AND revision=?`, b.Mode, now, app, c.Target, c.Expected))
			if err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `DELETE FROM extension_binding_members WHERE app_id=? AND extension_id=?`, app, c.Target); err != nil {
				return err
			}
			for position, id := range b.Providers {
				if _, err = tx.Exec(ctx, `INSERT INTO extension_binding_members VALUES(?,?,?,?)`, app, c.Target, position, id); err != nil {
					return err
				}
			}
		default:
			return fault.New("INVALID_ARGUMENT", "plugin.action")
		}
		if err != nil {
			return err
		}
		if err := r.verifyRegistry(ctx, tx, next); err != nil {
			return err
		}
		return changedOne(tx.Exec(ctx, `UPDATE runtime_operations SET state='running',step='desired-committed',updated_at=?
			WHERE app_id=? AND operation_id=? AND state='staged' AND kind=? AND target_id=? AND request_digest=? AND expected_revision=?`,
			now, app, c.OperationID, "plugin."+c.Action, c.Target, c.Digest, c.Expected))
	})
}

func (r *processorRepository) verifyRegistry(ctx context.Context, tx storage.Tx, expected control.Registry) error {
	actual, err := r.Registry(ctx, tx)
	if err != nil {
		return err
	}
	want, err := jsonwire.Digest(expected)
	if err != nil {
		return err
	}
	got, err := jsonwire.Digest(actual)
	if err != nil || want != got {
		return fault.New("CONFLICT", "plugin.registry")
	}
	return nil
}

func (r *processorRepository) ObservePlugins(ctx context.Context, state control.Registry, observations map[string]control.PluginObservation) error {
	if len(state.Plugins) == 0 {
		return nil
	}
	return r.write(ctx, func(ctx context.Context, tx storage.Tx) error {
		if err := r.verifyRegistry(ctx, tx, state); err != nil {
			return err
		}
		ids := make([]string, 0, len(state.Plugins))
		for id := range state.Plugins {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			p, o := state.Plugins[id], observations[id]
			if o.Generation == "" || o.State == "ready" && (o.ContributionID == "" || p.Desired != "enabled") {
				return fmt.Errorf("missing processor generation or contribution")
			}
			var selection, config, grant any
			contributions := map[string]string{}
			if o.ContributionID != "" {
				contributions[o.ContributionID] = o.State
				selection, config, grant = p.Revision, p.ConfigRevision, p.GrantRevision
			} else if p.Desired == "disabled" {
				selection = p.Revision
			}
			states, _ := json.Marshal(contributions)
			_, err := tx.Exec(ctx, `INSERT INTO plugin_observations VALUES(?,?,?,?,?,?,?,?,?,?,?,?)
				ON CONFLICT(app_id,plugin_id) DO UPDATE SET host_epoch=excluded.host_epoch,generation=excluded.generation,release=excluded.release,state=excluded.state,
				applied_selection_revision=excluded.applied_selection_revision,applied_config_revision=excluded.applied_config_revision,
				applied_grant_revision=excluded.applied_grant_revision,contribution_states_json=excluded.contribution_states_json,error_code=excluded.error_code,updated_at=excluded.updated_at`,
				r.db.AppID(), id, r.db.Ownership().HostEpoch, o.Generation, p.Release, o.State, selection, config, grant, string(states), nullable(o.ErrorCode), millis())
			if err != nil {
				return err
			}
		}
		return nil
	})
}
