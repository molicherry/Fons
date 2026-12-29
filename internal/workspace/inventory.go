//go:build fons_data || fons_web

package workspace

import (
	"context"
	"database/sql"

	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
)

// Keep the schema inventory shared by live startup and the offline verifier.
// Only a new, isolated recovery branch receives migration 0002.
func (h *Host) primaryMigrations() []storage.Migration {
	v := h.config
	var ms []storage.Migration
	if v.Driver == "sqlite" {
		ms = sqlite.ControlMigrations()
	} else {
		ms = pgMigrations()
	}
	ms = append(ms, workspaceMigration())
	ms = append(ms, h.businessMigrations(v.Driver == "postgres", true)...)
	ms = append(ms, h.dataMigrations()...)
	if v.RuntimePin != "" {
		ms = append(ms, webMigrations()...)
	}
	if v.RecoveryLineage != "" {
		ms = append(ms, historyMigration())
	}
	return ms
}

func historyMigration() storage.Migration {
	return storage.Migration{Owner: "fons.workspace", ID: "0002", SQL: `CREATE TABLE workspace_window_history(
 app_id TEXT NOT NULL REFERENCES fons_meta(app_id),
 command_id TEXT NOT NULL,
 window_epoch TEXT NOT NULL CHECK(length(window_epoch)=32),
 storage_identity TEXT NOT NULL CHECK(length(storage_identity)=32),
 PRIMARY KEY(app_id,command_id,window_epoch)
);`}
}

// The normalized slot is locked. Check the bootstrap binding before Open can
// replace a live owner's epoch in an accidentally substituted SQLite file.
func checkLocalOwner(ctx context.Context, path string, v Config) error {
	u := sqlite.FileURL(path)
	u.RawQuery = "mode=ro"
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	defer db.Close()
	var app, id, lineage string
	if err = db.QueryRowContext(ctx, `SELECT app_id,storage_identity,owner_lineage FROM fons_ownership WHERE slot=1 AND format_version=1`).Scan(&app, &id, &lineage); err != nil || app != v.App || id != v.StorageID || v.RecoveryLineage != "" && lineage != v.RecoveryLineage {
		return storage.ErrOwnershipLost
	}
	stmt, args := storage.BranchCheck(v.App, historyMigration(), v.RecoveryLineage != "")
	var ok bool
	if e := db.QueryRowContext(ctx, stmt, args...).Scan(&ok); e != nil || !ok {
		return storage.ErrOwnershipLost
	}
	return nil
}
