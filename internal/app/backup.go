package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
	modernsqlite "modernc.org/sqlite"
)

const (
	backupVersion          = "fons-backup/v1"
	processorBackupVersion = "fons-backup/v2"
	backupArtifacts        = "artifacts"
	backupDatabase         = "database.sqlite"
	backupManifestFile     = "manifest.json"
	// PublishFile takes bytes. Keep the first single-store maintenance workflow
	// bounded rather than allocating the size of an arbitrary deployment.
	maxBackupBytes int64 = 64 << 20
)

type backupMigration struct {
	Owner    string `json:"owner"`
	ID       string `json:"id"`
	Checksum string `json:"checksum"`
}

// Only the tagged composition root can supply an artifact inventory.
// The primary backup format stays strict and contains no plugin files.
type backupFiles interface {
	capture(context.Context, *sql.Conn, string) error
	metadata() json.RawMessage
	transfer(context.Context, string, string, bool) error
}

type backupLayout struct {
	schema     int
	migrations []storage.Migration
	files      backupFiles
	inspect    func(context.Context, *sql.Conn) error
}

// ProcessorSupport is a build constant. Keep inventory and publication
// paths unreachable in the default executable, including manifest checks.
func (l backupLayout) hasArtifacts() bool { return ProcessorSupport && l.files != nil }

func layoutFor(version string) (backupLayout, error) {
	if version == backupVersion {
		return backupLayout{schema: 1, migrations: migrations()}, nil
	}
	if ProcessorSupport && version == processorBackupVersion {
		return processorLayout(), nil
	}
	return backupLayout{}, fault.New("UNSUPPORTED_VERSION", "backup.manifest-incompatible")
}

type backupManifest struct {
	layout          backupLayout
	Processors      json.RawMessage   `json:"processors,omitempty"`
	Version         string            `json:"version"`
	AppID           string            `json:"app_id"`
	OwnershipFormat int               `json:"ownership_format"`
	BuiltinRelease  string            `json:"builtin_release"`
	SchemaLocks     []backupMigration `json:"schema_locks"`
	SHA256          map[string]string `json:"sha256"`
	KeyRefs         []string          `json:"key_refs"`
	SourceCount     int               `json:"source_count"`
	OperationID     string            `json:"operation_id"`
	CreatedAt       string            `json:"created_at"`
}

func compiledSchemaLocks(ms []storage.Migration) []backupMigration {
	locks := make([]backupMigration, 0, len(ms))
	for _, m := range ms {
		h := sha256.Sum256([]byte(m.SQL))
		locks = append(locks, backupMigration{m.Owner, m.ID, hex.EncodeToString(h[:])})
	}
	sort.Slice(locks, func(i, j int) bool {
		if locks[i].Owner != locks[j].Owner {
			return locks[i].Owner < locks[j].Owner
		}
		return locks[i].ID < locks[j].ID
	})
	return locks
}

func snapshotDSN(path string, readonly bool) string {
	u := sqlite.FileURL(path)
	q := u.Query()
	if readonly {
		q.Set("mode", "ro")
	} else {
		q.Set("mode", "rw")
		q.Add("_pragma", "foreign_keys(1)")
		q.Add("_pragma", "journal_mode(DELETE)")
		q.Add("_pragma", "synchronous(FULL)")
	}
	q.Add("_pragma", "busy_timeout(3000)")
	u.RawQuery = q.Encode()
	return u.String()
}

func openSnapshot(ctx context.Context, path string, readonly bool) (*sql.DB, *sql.Conn, error) {
	db, err := sql.Open("sqlite", snapshotDSN(path, readonly))
	if err != nil {
		return nil, nil, err
	}
	db.SetMaxOpenConns(1)
	conn, err := db.Conn(ctx)
	if err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	return db, conn, nil
}

// OfflineBackup requires a maintenance window with every source writer stopped.
// It refuses an owned slot and never changes source ownership or migrations.
// The last publication is manifest.json: a directory without it is incomplete.
func OfflineBackup(ctx context.Context, configPath, bundleDir, operationID string) error {
	return offlineBackup(ctx, configPath, bundleDir, operationID, "", nil)
}

func offlineBackup(ctx context.Context, configPath, bundleDir, operationID, sourceRelease string, pin *string) error {
	if !validID(operationID) || len(operationID) > 128 {
		return fault.New("INVALID_ARGUMENT", "backup.operation-id")
	}
	c, err := LoadConfig(configPath)
	if err != nil {
		return err
	}
	lock, err := local.Acquire(c.Location)
	if err != nil {
		return ownershipError(err)
	}
	defer lock.Close()
	db, conn, err := openSnapshot(ctx, lock.Database(), true)
	if err != nil {
		return err
	}
	defer db.Close()
	defer conn.Close()
	if _, err = conn.ExecContext(ctx, "BEGIN"); err != nil {
		return err
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")
	r := sourceRelease
	if r == "" {
		r, err = release()
		if err != nil {
			return err
		}
	}
	version := backupVersion
	if ProcessorSupport {
		var schema int
		if err = conn.QueryRowContext(ctx, "SELECT framework_schema FROM fons_meta WHERE slot=1").Scan(&schema); err != nil {
			return err
		}
		if schema == 2 {
			version = processorBackupVersion
		}
	}
	layout, err := layoutFor(version)
	if err != nil {
		return err
	}
	var pages, pageSize int64
	if err = conn.QueryRowContext(ctx, "PRAGMA page_count").Scan(&pages); err != nil {
		return err
	}
	if err = conn.QueryRowContext(ctx, "PRAGMA page_size").Scan(&pageSize); err != nil {
		return err
	}
	if pages < 1 || pageSize < 1 || pages > maxBackupBytes/pageSize {
		return fault.New("RESOURCE_EXHAUSTED", "backup.database-bytes")
	}
	if err = validateBackupDatabase(ctx, conn, c.AppID, r, layout); err != nil {
		return err
	}
	if ProcessorSupport {
		if err = checkProcessorPaths(bundleDir, lock.Database(), configPath); err != nil {
			return err
		}
	}
	bundle, err := newEmptyBundle(bundleDir)
	if err != nil {
		return err
	}
	staging, err := os.CreateTemp(bundle, ".fons-backup-")
	if err != nil {
		return err
	}
	stagePath := staging.Name()
	_ = staging.Close()
	defer removeSnapshot(stagePath)
	err = conn.Raw(func(raw any) error {
		backuper, ok := raw.(interface {
			NewBackup(string) (*modernsqlite.Backup, error)
		})
		if !ok {
			return errors.New("SQLite backup capability unavailable")
		}
		b, e := backuper.NewBackup(snapshotDSN(stagePath, false))
		if e != nil {
			return e
		}
		finished := false
		defer func() {
			if !finished {
				_ = b.Finish()
			}
		}()
		for {
			if e = ctx.Err(); e != nil {
				return e
			}
			more, stepErr := b.Step(128)
			if stepErr != nil {
				return stepErr
			}
			if !more {
				break
			}
		}
		e = b.Finish()
		finished = true
		return e
	})
	if err != nil {
		return err
	}
	data, err := readBackupFile(stagePath, maxBackupBytes)
	if err != nil {
		return err
	}
	if err = validateSnapshotBytes(ctx, data, c.AppID, r, layout); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	removeSnapshot(stagePath)
	if err = local.PublishFile(filepath.Join(bundle, backupDatabase), data, 0600); err != nil {
		return err
	}
	h := sha256.Sum256(data)
	m := backupManifest{
		Version: version, AppID: c.AppID, OwnershipFormat: 1, BuiltinRelease: r,
		SchemaLocks: compiledSchemaLocks(layout.migrations), SHA256: map[string]string{backupDatabase: hex.EncodeToString(h[:])},
		KeyRefs: []string{}, SourceCount: 1, OperationID: operationID, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	if layout.hasArtifacts() {
		if err = layout.files.transfer(ctx, lock.Database()+".plugins", filepath.Join(bundle, backupArtifacts), false); err != nil {
			return err
		}
		m.Processors = layout.files.metadata()
	}
	encoded, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	if len(encoded) > 65536 {
		return fault.New("RESOURCE_EXHAUSTED", "backup.manifest-size")
	}
	if err = local.PublishFile(filepath.Join(bundle, backupManifestFile), encoded, 0600); err != nil {
		return fault.New("COMMIT_UNKNOWN", "backup.manifest-publication")
	}
	if pin != nil {
		*pin = backupPin(encoded)
	}
	return nil
}

func newEmptyBundle(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(abs)
	if errors.Is(err, os.ErrNotExist) {
		if err = os.MkdirAll(filepath.Dir(abs), 0700); err != nil {
			return "", err
		}
		if err = os.Mkdir(abs, 0700); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	} else if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fault.New("INVALID_ARGUMENT", "backup.directory")
	}
	d, err := os.Open(abs)
	if err != nil {
		return "", err
	}
	defer d.Close()
	entries, err := d.Readdirnames(1)
	if err != nil && err != io.EOF {
		return "", err
	}
	if len(entries) != 0 {
		return "", fault.New("CONFLICT", "backup.directory-not-empty")
	}
	return abs, nil
}

func removeSnapshot(path string) {
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		_ = os.Remove(path + suffix)
	}
}

func readBackupFile(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fault.New("INVALID_ARGUMENT", "backup.file-type")
	}
	if info.Size() > limit {
		return nil, fault.New("RESOURCE_EXHAUSTED", "backup.database-bytes")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) {
		return nil, fault.New("CONFLICT", "backup.file-changed")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fault.New("RESOURCE_EXHAUSTED", "backup.database-bytes")
	}
	return data, nil
}

type backupReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func compiledBackupSchema(ctx context.Context, inventory []storage.Migration) (map[string]string, error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, sqlite.BootstrapDDL()); err != nil {
		return nil, err
	}
	for _, m := range inventory {
		if _, err = db.ExecContext(ctx, m.SQL); err != nil {
			return nil, err
		}
	}
	return readBackupSchema(ctx, db)
}

func readBackupSchema(ctx context.Context, q backupReader) (map[string]string, error) {
	rows, err := q.QueryContext(ctx, "SELECT type,name,sql FROM sqlite_schema WHERE name NOT GLOB 'sqlite_*'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	objects := map[string]string{}
	for rows.Next() {
		var kind, name, statement string
		if err = rows.Scan(&kind, &name, &statement); err != nil {
			return nil, err
		}
		objects[kind+"\x00"+name] = statement
	}
	return objects, rows.Err()
}

func validateBackupDatabase(ctx context.Context, q *sql.Conn, appID, builtinRelease string, layout backupLayout) error {
	bad := func() error { return fault.New("NOT_READY", "backup.database-mismatch") }
	var integrity string
	if err := q.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		return bad()
	}
	foreign, err := q.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return bad()
	}
	invalid := foreign.Next()
	e := foreign.Err()
	_ = foreign.Close()
	if invalid || e != nil {
		return bad()
	}
	var count, format, schema int
	var app, identity, lineage, epoch string
	var term int64
	if err = q.QueryRowContext(ctx, "SELECT count(*) FROM fons_ownership").Scan(&count); err != nil || count != 1 {
		return bad()
	}
	if err = q.QueryRowContext(ctx, "SELECT app_id,format_version,storage_identity,owner_lineage,owner_term,host_epoch FROM fons_ownership WHERE slot=1").Scan(&app, &format, &identity, &lineage, &term, &epoch); err != nil || app != appID || format != 1 || !backupHex(identity, 32) || !backupHex(lineage, 32) || term < 1 || epoch == "" {
		return bad()
	}
	if err = q.QueryRowContext(ctx, "SELECT app_id,framework_schema FROM fons_meta WHERE slot=1").Scan(&app, &schema); err != nil || app != appID || schema != layout.schema {
		return bad()
	}
	locks := compiledSchemaLocks(layout.migrations)
	expected := map[string]string{}
	for _, m := range locks {
		expected[m.Owner+"\x00"+m.ID] = m.Checksum
	}
	rows, err := q.QueryContext(ctx, "SELECT app_id,source_id,owner,migration_id,checksum,state FROM schema_migrations")
	if err != nil {
		return bad()
	}
	for rows.Next() {
		var source, owner, id, checksum, state string
		if err = rows.Scan(&app, &source, &owner, &id, &checksum, &state); err != nil {
			_ = rows.Close()
			return bad()
		}
		key := owner + "\x00" + id
		if app != appID || source != "primary" || state != "applied" || expected[key] != checksum || checksum == "" {
			_ = rows.Close()
			return bad()
		}
		delete(expected, key)
	}
	e = rows.Err()
	_ = rows.Close()
	if e != nil || len(expected) != 0 {
		return bad()
	}
	wantSchema, err := compiledBackupSchema(ctx, layout.migrations)
	if err != nil {
		return err
	}
	actualSchema, err := readBackupSchema(ctx, q)
	if err != nil || len(actualSchema) != len(wantSchema) {
		return bad()
	}
	for key, statement := range wantSchema {
		if actualSchema[key] != statement {
			return bad()
		}
	}
	rows, err = q.QueryContext(ctx, "SELECT app_id,module_id,release FROM module_selections")
	if err != nil {
		return bad()
	}
	count = 0
	for rows.Next() {
		var module, selected string
		if err = rows.Scan(&app, &module, &selected); err != nil || app != appID || module != headless.ModuleID || selected != builtinRelease {
			_ = rows.Close()
			return fault.New("UNSUPPORTED_VERSION", "backup.release-mismatch")
		}
		count++
	}
	e = rows.Err()
	_ = rows.Close()
	if e != nil || count != 1 {
		return bad()
	}
	if err = q.QueryRowContext(ctx, "SELECT count(*) FROM module_configs WHERE app_id=? AND module_id=? AND contract_version='1.0.0'", appID, headless.ModuleID).Scan(&count); err != nil || count != 1 {
		return bad()
	}
	if err = q.QueryRowContext(ctx, "SELECT count(*) FROM module_configs").Scan(&count); err != nil || count != 1 {
		return bad()
	}
	if err = q.QueryRowContext(ctx, "SELECT count(*) FROM extension_bindings").Scan(&count); err != nil || count != 1 {
		return bad()
	}
	if layout.hasArtifacts() {
		if err = layout.files.capture(ctx, q, appID); err != nil {
			return err
		}
	} else if err = q.QueryRowContext(ctx, "SELECT count(*) FROM extension_bindings WHERE app_id=? AND extension_id=? AND contract_version=? AND provider_id=?", appID, headless.ExtensionID, headless.ContractVersion, headless.ProviderID).Scan(&count); err != nil || count != 1 {
		return bad()
	}
	if err = q.QueryRowContext(ctx, "SELECT count(*) FROM fons_idempotency_windows WHERE app_id=? AND command_id=? AND retry_window_ms=?", appID, headless.CommandID, headless.RetryWindowMS).Scan(&count); err != nil || count != 1 {
		return bad()
	}
	if err = q.QueryRowContext(ctx, "SELECT count(*) FROM fons_idempotency_windows").Scan(&count); err != nil || count != 1 {
		return bad()
	}
	// Multi-source and encrypted-key restoration require separate manifests and
	// maintenance protocols. Do not silently accept them in this F1 path.
	if err = q.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE type='table' AND name IN ('data_sources','source_ownership','key_versions')").Scan(&count); err != nil || count != 0 {
		return fault.New("UNSUPPORTED_VERSION", "backup.single-source-only")
	}
	return nil
}

func backupHex(s string, n int) bool {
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

// Validate the exact bytes whose digest was checked, without opening a second
// path that could be replaced between validation and publication. SQLite's
// deserializer operates only on private in-memory data, never the source file.
func validateSnapshotBytes(ctx context.Context, data []byte, appID, builtinRelease string, layout backupLayout) error {
	if len(data) < 100 || string(data[:16]) != "SQLite format 3\x00" {
		return fault.New("INVALID_ARGUMENT", "backup.database-format")
	}
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	// An in-memory SQLite connection cannot enter WAL mode. This changes only
	// the private validation copy's journal flags; persisted bytes stay intact.
	copyData := append([]byte(nil), data...)
	copyData[18], copyData[19] = 1, 1
	err = conn.Raw(func(raw any) error {
		d, ok := raw.(interface{ Deserialize([]byte) error })
		if !ok {
			return errors.New("SQLite snapshot validation unavailable")
		}
		return d.Deserialize(copyData)
	})
	if err != nil {
		return err
	}
	if _, err = conn.ExecContext(ctx, "PRAGMA query_only=ON"); err != nil {
		return err
	}
	if err = validateBackupDatabase(ctx, conn, appID, builtinRelease, layout); err != nil {
		return err
	}
	if ProcessorSupport && layout.inspect != nil {
		return layout.inspect(ctx, conn)
	}
	return nil
}

func backupPin(b []byte) string {
	h := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(h[:])
}

func verifiedBundle(ctx context.Context, bundleDir string) (backupManifest, []byte, error) {
	r, err := release()
	if err != nil {
		return backupManifest{}, nil, err
	}
	return verifyBundle(ctx, bundleDir, r, "")
}

func verifyBundle(ctx context.Context, bundleDir, r, pin string) (backupManifest, []byte, error) {
	var m backupManifest
	info, err := os.Lstat(bundleDir)
	if err != nil {
		return m, nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return m, nil, fault.New("INVALID_ARGUMENT", "backup.directory")
	}
	encoded, err := readBackupFile(filepath.Join(bundleDir, backupManifestFile), 65536)
	if err != nil {
		return m, nil, err
	}
	if pin != "" && backupPin(encoded) != pin {
		return m, nil, fault.New("INVALID_ARGUMENT", "backup.manifest-pin")
	}
	if err = jsonwire.StrictDecode(encoded, &m); err != nil {
		return m, nil, fault.New("INVALID_ARGUMENT", "backup.manifest-format")
	}
	m.layout, err = layoutFor(m.Version)
	if err != nil {
		return m, nil, err
	}
	if m.layout.hasArtifacts() != (m.Processors != nil) || m.OwnershipFormat != 1 || m.SourceCount != 1 || !validID(m.AppID) || !validID(m.OperationID) || len(m.OperationID) > 128 || m.KeyRefs == nil || len(m.KeyRefs) != 0 || m.BuiltinRelease != r {
		return m, nil, fault.New("UNSUPPORTED_VERSION", "backup.manifest-incompatible")
	}
	if _, err = time.Parse(time.RFC3339Nano, m.CreatedAt); err != nil {
		return m, nil, fault.New("INVALID_ARGUMENT", "backup.manifest-time")
	}
	expected := compiledSchemaLocks(m.layout.migrations)
	if len(m.SchemaLocks) != len(expected) {
		return m, nil, fault.New("UNSUPPORTED_VERSION", "backup.schema-locks")
	}
	for i := range expected {
		if m.SchemaLocks[i] != expected[i] {
			return m, nil, fault.New("UNSUPPORTED_VERSION", "backup.schema-locks")
		}
	}
	if len(m.SHA256) != 1 || !backupHex(m.SHA256[backupDatabase], 64) {
		return m, nil, fault.New("INVALID_ARGUMENT", "backup.manifest-digest")
	}
	want := map[string]bool{backupDatabase: true, backupManifestFile: true}
	if m.layout.hasArtifacts() {
		want[backupArtifacts] = true
	}
	d, err := os.Open(bundleDir)
	if err != nil {
		return m, nil, err
	}
	names, err := d.Readdirnames(len(want) + 1)
	_ = d.Close()
	if err != nil || len(names) != len(want) {
		return m, nil, fault.New("INVALID_ARGUMENT", "backup.bundle-inventory")
	}
	for _, name := range names {
		if !want[name] {
			return m, nil, fault.New("INVALID_ARGUMENT", "backup.bundle-inventory")
		}
	}
	data, err := readBackupFile(filepath.Join(bundleDir, backupDatabase), maxBackupBytes)
	if err != nil {
		return m, nil, err
	}
	h := sha256.Sum256(data)
	if hex.EncodeToString(h[:]) != m.SHA256[backupDatabase] {
		return m, nil, fault.New("INVALID_ARGUMENT", "backup.digest-mismatch")
	}
	if err = validateSnapshotBytes(ctx, data, m.AppID, r, m.layout); err != nil {
		return m, nil, err
	}
	if m.layout.hasArtifacts() {
		files := m.layout.files
		got, e := jsonwire.Digest(m.Processors)
		expected, e2 := jsonwire.Digest(files.metadata())
		if e != nil || e2 != nil || got != expected {
			return m, nil, fault.New("INVALID_ARGUMENT", "backup.artifact-inventory")
		}
		if err = files.transfer(ctx, filepath.Join(bundleDir, backupArtifacts), "", true); err != nil {
			return m, nil, err
		}
	}
	return m, data, nil
}

// Restore supports one primary SQLite store in a maintenance window. The
// operator must have stopped all old writers before restoring elsewhere; a
// copied bundle cannot revoke an independently restarted machine's authority.
// All bundle checks happen before destination files or locks are created.
func Restore(ctx context.Context, bundleDir, configPath, location string) error {
	m, data, err := verifiedBundle(ctx, bundleDir)
	if err != nil {
		return err
	}
	return restoreVerified(ctx, bundleDir, configPath, location, m, data, restoreOptions{})
}

// The tagged upgrader may re-pin the Host and migrate only a private copy.
// No live database or backup is ever a migration target.
type upgradeSnapshot func(context.Context, string, backupManifest) (backupLayout, string, error)

type restoreOptions struct {
	upgrade upgradeSnapshot
	inspect func(context.Context, *sql.Conn) error
}

func restoreVerified(ctx context.Context, bundleDir, configPath, location string, m backupManifest, data []byte, options restoreOptions) error {
	configAbs, err := filepath.Abs(configPath)
	if err != nil {
		return err
	}
	if location == "" {
		return fault.New("INVALID_ARGUMENT", "restore.location")
	}
	if !filepath.IsAbs(location) {
		location = filepath.Join(filepath.Dir(configAbs), location)
	}
	location, err = filepath.Abs(location)
	if err != nil {
		return err
	}
	if ProcessorSupport {
		if err = checkProcessorPaths(bundleDir, location, configAbs); err != nil {
			return err
		}
	}
	for _, reserved := range []string{location, location + ".lock", location + "-wal", location + "-shm", location + "-journal"} {
		if configAbs == reserved {
			return fault.New("INVALID_ARGUMENT", "restore.path-collision")
		}
	}
	if err = mustNotExist(configAbs); err != nil {
		return err
	}
	if err = mustNotExist(location); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(location), 0700); err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(configAbs), 0700); err != nil {
		return err
	}
	location, err = local.NormalizeDatabase(location)
	if err != nil {
		return err
	}
	// Recheck after canonicalizing: a different spelling through a directory
	// alias can otherwise name the database, its lock, or a SQLite sidecar.
	// Reject before taking a lock or publishing any restored storage file.
	if err = validateBootstrapPaths(configAbs, location); err != nil {
		return err
	}
	lock, err := local.Acquire(location)
	if err != nil {
		return ownershipError(err)
	}
	defer lock.Close()
	if err = mustNotExist(location); err != nil {
		return err
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if err = mustNotExist(location + suffix); err != nil {
			return err
		}
	}
	if ProcessorSupport {
		if err = mustNotExist(location + ".plugins"); err != nil {
			return err
		}
	}
	// Isolate temporary SQLite sidecars and the optional migration lock.
	private, err := os.MkdirTemp(filepath.Dir(location), ".fons-restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(private)
	stage, err := os.CreateTemp(private, "snapshot-")
	if err != nil {
		return err
	}
	stagePath := stage.Name()
	if _, err = stage.Write(data); err != nil {
		_ = stage.Close()
		return err
	}
	if err = stage.Sync(); err != nil {
		_ = stage.Close()
		return err
	}
	if err = stage.Close(); err != nil {
		return err
	}
	if err = resetRestoredIdentities(ctx, stagePath, m.AppID, m.layout.hasArtifacts()); err != nil {
		return err
	}
	layout, target := m.layout, m.BuiltinRelease
	if ProcessorSupport && options.upgrade != nil {
		layout, target, err = options.upgrade(ctx, stagePath, m)
		if err != nil {
			return err
		}
	}
	restored, err := readBackupFile(stagePath, maxBackupBytes)
	if err != nil {
		return err
	}
	layout.inspect = options.inspect
	if err = validateSnapshotBytes(ctx, restored, m.AppID, target, layout); err != nil {
		return err
	}
	if m.layout.hasArtifacts() {
		// Re-open each source by its validated pin. A concurrent replacement
		// cannot supply different bytes between preflight and publication.
		if err = m.layout.files.transfer(ctx, filepath.Join(bundleDir, backupArtifacts), location+".plugins", true); err != nil {
			return err
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = local.PublishFile(location, restored, 0600); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fault.New("CONFLICT", "restore.destination-exists")
		}
		return fault.New("COMMIT_UNKNOWN", "restore.database-publication")
	}
	c := Config{Version: BootstrapVersion, AppID: m.AppID, Database: "sqlite", Location: location}
	encoded, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(configAbs), 0700); err != nil {
		return fault.New("COMMIT_UNKNOWN", "restore.configuration-publication")
	}
	if err = local.PublishFile(configAbs, append(encoded, '\n'), 0600); err != nil {
		return fault.New("COMMIT_UNKNOWN", "restore.configuration-publication")
	}
	return nil
}

func mustNotExist(path string) error {
	if _, err := os.Lstat(path); err == nil {
		return fault.New("CONFLICT", "restore.destination-exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func backupRandomIdentity() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func resetRestoredIdentities(ctx context.Context, path, appID string, processors bool) error {
	db, conn, err := openSnapshot(ctx, path, false)
	if err != nil {
		return err
	}
	defer db.Close()
	defer conn.Close()
	defer conn.ExecContext(context.Background(), "ROLLBACK")
	if _, err = conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	lineage, err := backupRandomIdentity()
	if err != nil {
		return err
	}
	epoch, err := backupRandomIdentity()
	if err != nil {
		return err
	}
	if _, err = conn.ExecContext(ctx, "UPDATE fons_ownership SET owner_lineage=?,owner_term=1,host_epoch=?,changed_at=? WHERE slot=1 AND app_id=?", lineage, epoch, time.Now().UnixMilli(), appID); err != nil {
		return err
	}
	rows, err := conn.QueryContext(ctx, "SELECT command_id FROM fons_idempotency_windows WHERE app_id=?", appID)
	if err != nil {
		return err
	}
	var commands []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			_ = rows.Close()
			return err
		}
		commands = append(commands, id)
	}
	e := rows.Err()
	_ = rows.Close()
	if e != nil {
		return e
	}
	for _, command := range commands {
		window, err := backupRandomIdentity()
		if err != nil {
			return err
		}
		if _, err = conn.ExecContext(ctx, "UPDATE fons_idempotency_windows SET window_epoch=? WHERE app_id=? AND command_id=?", window, appID, command); err != nil {
			return err
		}
	}
	if _, err = conn.ExecContext(ctx, "DELETE FROM module_observations WHERE app_id=?", appID); err != nil {
		return err
	}
	if ProcessorSupport && processors {
		if _, err = conn.ExecContext(ctx, "DELETE FROM plugin_observations"); err != nil {
			return err
		}
	}
	// Preserve operation state and step evidence. Normal startup reconciles all
	// nonterminal rows; replacing a staged operation's state could incorrectly
	// suggest its desired CAS committed, and overwriting a running step would
	// erase the recovery evidence for a CAS that actually did commit.
	if err = ctx.Err(); err != nil {
		return err
	}
	if _, err = conn.ExecContext(ctx, "COMMIT"); err != nil {
		return fmt.Errorf("%w: restore identity transaction", storage.ErrCommitUnknown)
	}
	return nil
}
