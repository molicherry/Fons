//go:build fons_wasm && (linux || windows)

package app

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"time"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/plugin"
	"fons.dev/fons/internal/plugin/artifact"
	"fons.dev/fons/internal/plugin/wasm"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
)

// BackupPinned also covers existing schema-2 installations predating the
// backup command. A release override is checked against the source selection.
func BackupPinned(ctx context.Context, config, out, id, from string) (string, error) {
	if from != "" && !artifact.ValidRelease(from) {
		return "", fault.New("INVALID_ARGUMENT", "backup.release-pin")
	}
	var pin string
	err := offlineBackup(ctx, config, out, id, from, &pin)
	return pin, err
}

type RestoreReport struct {
	State     string `json:"state"`
	AppID     string `json:"app_id"`
	BackupID  string `json:"backup_operation_id"`
	Release   string `json:"builtin_release"`
	Schema    int    `json:"framework_schema"`
	Artifacts int    `json:"artifacts"`
	StorageID string `json:"storage_identity"`
	Epoch     string `json:"host_epoch"`
	Pending   int64  `json:"pending_operations,string"`
}

// RestorePinned never selects a release based on metadata alone. An upgrade
// targets this executable. Rollback materializes the old database and exact
// release for use by the old binary. Neither operation modifies its input.
func RestorePinned(ctx context.Context, action, bundle, config, location, source, pin string) (RestoreReport, error) {
	var report RestoreReport
	current, err := release()
	if err != nil {
		return report, err
	}
	var upgrade upgradeSnapshot
	switch action {
	case "restore":
		source = current
		report.State = "restored"
	case "upgrade":
		upgrade = upgradeProcessorSnapshot
		report.State = "upgraded"
	case "rollback":
		report.State = "rolled-back"
	default:
		return report, fault.New("INVALID_ARGUMENT", "restore.action")
	}
	if !artifact.ValidRelease(source) || (pin != "" || action != "restore") && !artifact.ValidRelease(pin) {
		return report, fault.New("INVALID_ARGUMENT", "restore.pins")
	}
	m, data, err := verifyBundle(ctx, bundle, source, pin)
	if err != nil {
		return report, err
	}
	if upgrade != nil {
		if source == current && m.layout.schema == 2 {
			return report, fault.New("CONFLICT", "upgrade.already-current")
		}
		if files, ok := m.layout.files.(*processorFiles); ok {
			if err = files.checkUpgrade(ctx, bundle); err != nil {
				return report, err
			}
		}
	}
	report.AppID, report.BackupID = m.AppID, m.OperationID
	// Read the same verified bytes that will be published under the slot
	// lock. A new Host may claim another epoch as soon as that lock drops.
	options := restoreOptions{upgrade: upgrade, inspect: func(ctx context.Context, conn *sql.Conn) error {
		err := conn.QueryRowContext(ctx, `SELECT o.storage_identity,o.host_epoch,m.framework_schema,s.release,
			(SELECT count(*) FROM runtime_operations WHERE state NOT IN ('succeeded','failed'))
			FROM fons_ownership o JOIN fons_meta m USING(app_id) JOIN module_selections s USING(app_id)
			WHERE o.app_id=? AND s.module_id=?`, m.AppID, headless.ModuleID).Scan(&report.StorageID, &report.Epoch, &report.Schema, &report.Release, &report.Pending)
		if err == nil && report.Schema == 2 {
			err = conn.QueryRowContext(ctx, "SELECT count(*) FROM plugin_releases").Scan(&report.Artifacts)
		}
		return err
	}}
	if err = restoreVerified(ctx, bundle, config, location, m, data, options); err != nil {
		return RestoreReport{}, err
	}
	return report, nil
}

// Compile enabled selections against the target ABI before creating the
// destination. Never execute a guest, auto-grant, or demand that disabled
// (possibly failed) candidates can currently be activated.
func (p *processorFiles) checkUpgrade(ctx context.Context, bundle string) error {
	if p.index.Pending != 0 {
		return fault.New("NOT_READY", "upgrade.pending")
	}
	root, err := filepath.Abs(filepath.Join(bundle, backupArtifacts))
	if err != nil {
		return err
	}
	host := wasm.NewHost()
	for _, r := range p.releases {
		a := p.state.Plugins[r.PluginID]
		if a.Desired != "enabled" || a.Release != r.Release {
			continue
		}
		b, err := plugin.LoadRelease(ctx, headless.ProcessorSpec().Profile, root, r)
		if err != nil {
			return err
		}
		program, err := host.Compile(ctx, b.Module)
		if err != nil {
			return err
		}
		<-program.Retire()
	}
	return nil
}

func upgradeProcessorSnapshot(ctx context.Context, path string, m backupManifest) (layout backupLayout, target string, err error) {
	target, err = release()
	if err != nil {
		return
	}
	// Use the normal ownership barrier and migration ledger, on a unique
	// private stage. Close/checkpoint WAL before reading the final bytes.
	lock, err := local.Acquire(path)
	if err != nil {
		return
	}
	defer lock.Close()
	db, err := sqlite.Open(ctx, lock.Database(), m.AppID, false)
	if err != nil {
		return
	}
	epoch := db.Ownership().HostEpoch
	err = db.Write(ctx, epoch, func(ctx context.Context, tx storage.Tx) error {
		var pending int
		if e := tx.QueryRow(ctx, "SELECT count(*) FROM runtime_operations WHERE state NOT IN ('succeeded','failed')").Scan(&pending); e != nil {
			return e
		}
		if pending != 0 {
			return fault.New("NOT_READY", "upgrade.pending")
		}
		if target == m.BuiltinRelease {
			return nil
		}
		res, e := tx.Exec(ctx, `UPDATE module_selections SET release=?,revision=revision+1,updated_at=?
			WHERE app_id=? AND module_id=? AND release=? AND revision<9223372036854775807`,
			target, time.Now().UnixMilli(), m.AppID, headless.ModuleID, m.BuiltinRelease)
		if e != nil {
			return e
		}
		if n, e := res.RowsAffected(); e != nil || n != 1 {
			return fault.New("CONFLICT", "upgrade.source-release")
		}
		return nil
	})
	if err == nil {
		_, err = sqlite.OpenProcessors(ctx, db, migrations(), seedFor(target), false)
	}
	err = errors.Join(err, db.Close())
	if err != nil {
		return
	}
	if info, e := os.Stat(path + "-wal"); !errors.Is(e, os.ErrNotExist) && (e != nil || info.Size() != 0) {
		err = fault.New("NOT_READY", "upgrade.uncheckpointed")
		return
	}
	layout = processorLayout()
	return
}

// Resolve aliases before creating any destination parents, including when
// several final components do not yet exist.
func prospectivePath(path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	tail := ""
	for {
		if _, e := os.Lstat(path); !errors.Is(e, os.ErrNotExist) {
			if e != nil {
				return "", e
			}
			real, e := filepath.EvalSymlinks(path)
			if e != nil {
				return "", e
			}
			return filepath.Join(real, tail), nil
		}
		parent := filepath.Dir(path)
		if parent == path {
			return "", os.ErrNotExist
		}
		tail, path = filepath.Join(filepath.Base(path), tail), parent
	}
}

func checkProcessorPaths(bundle, database, config string) error {
	b, err := prospectivePath(bundle)
	if err != nil {
		return err
	}
	db, err := prospectivePath(database)
	if err != nil {
		return err
	}
	c, err := prospectivePath(config)
	if err != nil {
		return err
	}
	inside := func(base, child string) bool {
		rel, e := filepath.Rel(base, child)
		return e == nil && filepath.IsLocal(rel)
	}
	if inside(b, db) || inside(b, c) || inside(db+".plugins", b) || inside(db+".plugins", c) || inside(b, db+".plugins") {
		return fault.New("INVALID_ARGUMENT", "restore.path-collision")
	}
	return nil
}
