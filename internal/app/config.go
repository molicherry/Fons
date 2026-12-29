// Package app is the composition root of the first headless application.
// Kernel code imports neither this package nor the example's implementation.
package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/controlwire"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
)

const BootstrapVersion = "fons-bootstrap/v1"

type Config struct {
	Version  string `json:"version"`
	AppID    string `json:"app_id"`
	Database string `json:"database"`
	Location string `json:"location"`
}

func validID(s string) bool {
	return len(s) > 0 && len(s) <= 255 && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}
func validateConfig(c Config) error {
	if c.Version != BootstrapVersion {
		return fault.New("UNSUPPORTED_VERSION", "bootstrap.version")
	}
	if !validID(c.AppID) || c.Database != "sqlite" || c.Location == "" {
		return fault.New("INVALID_ARGUMENT", "bootstrap.fields")
	}
	return nil
}
func LoadConfig(path string) (Config, error) {
	var c Config
	f, err := os.Open(path)
	if err != nil {
		return c, fault.New("INVALID_ARGUMENT", "bootstrap.unavailable")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || len(data) > 65536 {
		return c, fault.New("INVALID_ARGUMENT", "bootstrap.size")
	}
	if jsonwire.StrictDecode(data, &c) != nil {
		return c, fault.New("INVALID_ARGUMENT", "bootstrap.format")
	}
	if err = validateConfig(c); err != nil {
		return c, err
	}
	if !filepath.IsAbs(c.Location) {
		c.Location = filepath.Join(filepath.Dir(path), c.Location)
	}
	c.Location, err = local.NormalizeDatabase(c.Location)
	return c, err
}

var releaseOnce sync.Once
var binaryRelease string
var releaseErr error

// The immutable distribution identity is the digest of the actual executable.
// F1 deliberately rejects silently replacing it; upgrade is a later workflow.
func release() (string, error) {
	releaseOnce.Do(func() {
		p, e := os.Executable()
		if e != nil {
			releaseErr = e
			return
		}
		f, e := os.Open(p)
		if e != nil {
			releaseErr = e
			return
		}
		defer f.Close()
		h := sha256.New()
		_, releaseErr = io.Copy(h, f)
		binaryRelease = "sha256:" + hex.EncodeToString(h.Sum(nil))
	})
	return binaryRelease, releaseErr
}
func migrations() []storage.Migration {
	return append(sqlite.ControlMigrations(), headless.Migrations()...)
}
func seed(ctx context.Context, repo control.Repository) error {
	r, err := release()
	if err != nil {
		return err
	}
	return repo.Seed(ctx, seedFor(r))
}

func seedFor(r string) control.Seed {
	d := headless.NewCommand().Declaration()
	return control.Seed{Modules: []control.ModuleSeed{{ID: d.ModuleID, Release: r, ContractVersion: d.ContractVersion, Config: json.RawMessage(`{}`)}}, Bindings: []control.BindingSeed{{ID: d.ExtensionID, ContractVersion: d.ContractVersion, ProviderID: d.ProviderID}}, Windows: []control.WindowSeed{{CommandID: d.ID, RetryWindowMS: d.RetryWindowMS}}}
}

func Initialize(ctx context.Context, configPath string, c Config) error {
	if err := validateConfig(c); err != nil {
		return err
	}
	configAbs, err := filepath.Abs(configPath)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(c.Location) {
		c.Location = filepath.Join(filepath.Dir(configAbs), c.Location)
	}
	if err = os.MkdirAll(filepath.Dir(c.Location), 0700); err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(configAbs), 0700); err != nil {
		return err
	}
	c.Location, err = local.NormalizeDatabase(c.Location)
	if err != nil {
		return err
	}
	if err = validateBootstrapPaths(configAbs, c.Location); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if existing, e := os.ReadFile(configAbs); e == nil {
		var old Config
		if jsonwire.StrictDecode(existing, &old) != nil || old != c {
			return fault.New("CONFLICT", "bootstrap.exists")
		}
		// Idempotent init still acquires exclusion and validates the actual store.
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	lock, err := local.Acquire(c.Location)
	if err != nil {
		return ownershipError(err)
	}
	defer lock.Close()
	db, err := sqlite.Open(ctx, lock.Database(), c.AppID, true)
	if err != nil {
		return err
	}
	defer db.Close()
	if err = db.Migrate(ctx, db.Ownership().HostEpoch, migrations()); err != nil {
		return err
	}
	if err = seed(ctx, sqlite.NewControl(db)); err != nil {
		return err
	}
	// Storage initialization can create SQLite sidecars. Existence alone is not
	// proof that this path contains our bootstrap, even after the first check.
	if existing, e := os.ReadFile(configAbs); e == nil {
		var old Config
		if jsonwire.StrictDecode(existing, &old) != nil || old != c {
			return fault.New("CONFLICT", "bootstrap.exists")
		}
		return nil
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	return local.PublishFile(configAbs, data, 0600)
}

// Check the same canonical path spelling used by instance exclusion before
// creating a database or lock. SQLite owns its journal/WAL/SHM names too.
func validateBootstrapPaths(configPath, database string) error {
	config, err := local.NormalizeDatabase(configPath)
	if err != nil {
		return err
	}
	reserved := []string{database, database + ".lock", database + "-wal", database + "-shm", database + "-journal"}
	for _, path := range reserved {
		canonical, err := local.NormalizeDatabase(path)
		if err != nil {
			return err
		}
		if config == canonical {
			return fault.New("INVALID_ARGUMENT", "bootstrap.storage-path-collision")
		}
	}
	if config == local.Endpoint(database) {
		return fault.New("INVALID_ARGUMENT", "bootstrap.storage-path-collision")
	}
	return nil
}

func Request(ctx context.Context, configPath, method string, params any) (controlwire.Response, error) {
	c, err := LoadConfig(configPath)
	if err != nil {
		return controlwire.Response{}, err
	}
	conn, err := local.Dial(ctx, c.Location)
	if err != nil {
		return controlwire.Response{}, fault.New("NOT_READY", "host.unavailable")
	}
	response, err := controlwire.Call(ctx, conn, method, params)
	if err != nil && (method == "command.invoke" || method == "module.set" || method == "database.migrate" || method == "plugin.apply") {
		unknown := fault.New("COMMIT_UNKNOWN", "control.response-unavailable")
		if data, e := json.Marshal(params); e == nil {
			var fields struct {
				OperationID string `json:"operation_id"`
			}
			_ = json.Unmarshal(data, &fields)
			unknown.OperationID = fields.OperationID
		}
		return response, unknown
	}
	return response, err
}
func ownershipError(err error) error {
	if errors.Is(err, local.ErrLocked) {
		return fault.New("NOT_READY", "storage.already-owned")
	}
	if errors.Is(err, storage.ErrOwnershipLost) {
		return fault.New("OWNERSHIP_LOST", "storage.epoch")
	}
	if errors.Is(err, storage.ErrCommitUnknown) {
		return fault.New("COMMIT_UNKNOWN", "storage.commit")
	}
	return err
}
