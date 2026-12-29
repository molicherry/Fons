//go:build fons_data || fons_web

// Package workspace composes the optional F2 example. The default F1
// executable never imports this package or creates its tables or listeners.
package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/controlwire"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
)

type Config struct {
	App             string `json:"app_id"`
	Driver          string `json:"primary"`
	StorageID       string `json:"storage_identity,omitempty"`
	RecoveryLineage string `json:"recovery_lineage,omitempty"`
	Sources         bool   `json:"sources"`
	Events          bool   `json:"events"`
	Tasks           bool   `json:"tasks"`
	Cache           bool   `json:"cache"`
	Facts           bool   `json:"facts"`
	RuntimeDir      string `json:"runtime_dir,omitempty"`
	RuntimePin      string `json:"runtime_release,omitempty"`
}
type Host struct {
	config  Config
	root    string
	lock    *local.Lock
	raw     storage.Database
	gate    *core.Admission
	primary *core.Domain
	data    dataServices
	web     webServices
	stop    context.CancelFunc
	locks   operationLocks
}

var appID = regexp.MustCompile(`^[a-z][a-z0-9]*(?:[.-][a-z0-9]+)*$`)
var storageID = regexp.MustCompile(`^[a-f0-9]{32}$`)

func Location(root string) string     { return filepath.Join(root, "workspace.db") }
func invalid(reason string) error     { return fault.New("INVALID_ARGUMENT", "workspace."+reason) }
func unavailable(reason string) error { return fault.New("NOT_READY", "workspace."+reason) }
func disabled() error                 { return fault.New("UNSUPPORTED_VERSION", "workspace.disabled") }
func normalize(e error) error {
	switch {
	case errors.Is(e, storage.ErrOwnershipLost), errors.Is(e, local.ErrLocked):
		return fault.New("OWNERSHIP_LOST", "workspace.owner")
	case errors.Is(e, storage.ErrCommitUnknown):
		return fault.New("COMMIT_UNKNOWN", "workspace.commit")
	case errors.Is(e, storage.ErrMigration):
		return fault.New("UNSUPPORTED_VERSION", "workspace.migrations")
	}
	return e
}

func Init(ctx context.Context, root string, v Config) (Config, error) {
	if v.StorageID != "" || v.RecoveryLineage != "" || !filepath.IsAbs(root) {
		return Config{}, invalid("init")
	}
	if e := os.MkdirAll(root, 0700); e != nil {
		return Config{}, e
	}
	path := filepath.Join(root, "workspace.json")
	for _, p := range []string{path, Location(root), filepath.Join(root, "recovery.json"), filepath.Join(root, "recovery.intent")} {
		if _, e := os.Lstat(p); !errors.Is(e, os.ErrNotExist) {
			return Config{}, fault.New("CONFLICT", "workspace.exists")
		}
	}
	h, e := open(ctx, root, v, true, "")
	if e != nil {
		return Config{}, normalize(e)
	}
	defer h.close()
	v = h.config
	v.RuntimeDir = ""
	b, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		return Config{}, e
	}
	if e = local.PublishFile(path, append(b, '\n'), 0600); e != nil {
		return Config{}, e
	}
	return v, nil
}
func validateConfig(v Config, init bool) error {
	if v.RecoveryLineage != "" && (init || !storageID.MatchString(v.RecoveryLineage)) {
		return invalid("lineage")
	}
	if len(v.App) > 96 || !appID.MatchString(v.App) || v.Driver != "sqlite" && v.Driver != "postgres" || !init && (!storageID.MatchString(v.StorageID) || v.RuntimeDir != "") || v.RuntimePin == "" && v.RuntimeDir != "" {
		return invalid("config")
	}
	if !hasData && (v.Sources || v.Tasks || v.Events || v.Cache || v.Facts || v.Driver == "postgres") || !hasWeb && v.RuntimePin != "" {
		return disabled()
	}
	return nil
}

func open(ctx context.Context, root string, v Config, init bool, listen string) (*Host, error) {
	if err := validateConfig(v, init); err != nil {
		return nil, err
	}
	lock, e := local.Acquire(Location(root))
	if e != nil {
		return nil, e
	}
	h := &Host{config: v, root: root, lock: lock}
	ready := false
	defer func() {
		if !ready {
			h.close()
		}
	}()
	if init {
		// Repeat after acquiring the slot. Two initializers may both have passed the file preflight.
		for _, p := range []string{filepath.Join(root, "workspace.json"), lock.Database(), filepath.Join(root, "recovery.json"), filepath.Join(root, "recovery.intent")} {
			if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
				return nil, fault.New("CONFLICT", "workspace.exists")
			}
		}
	}
	if v.Driver == "sqlite" {
		if !init {
			if e = checkLocalOwner(ctx, lock.Database(), v); e != nil {
				return nil, e
			}
		}
		var primary storage.Database
		if !hasData && !init {
			primary, e = sqlite.OpenWeb(ctx, lock.Database(), v.App)
		} else {
			primary, e = sqlite.Open(ctx, lock.Database(), v.App, init)
		}
		if e != nil {
			return nil, e
		}
		// Attach only a live store. A typed nil in the Database interface
		// would panic during cleanup before the local lock is released.
		h.raw = primary
	} else {
		h.raw, e = openPG(ctx, v, init)
		if e != nil {
			return nil, e
		}
	}
	own := h.raw.Ownership()
	if !init && (own.StorageIdentity != v.StorageID || v.RecoveryLineage != "" && own.OwnerLineage != v.RecoveryLineage) {
		return nil, storage.ErrOwnershipLost
	}
	h.config.StorageID = own.StorageIdentity
	if e = h.raw.Migrate(ctx, own.HostEpoch, h.primaryMigrations()); e != nil {
		return nil, e
	}
	if e = sqlite.NewControl(h.raw).Seed(ctx, control.Seed{
		Modules:  []control.ModuleSeed{{ID: headless.ModuleID, Release: "workspace/v1", ContractVersion: headless.ContractVersion}},
		Bindings: []control.BindingSeed{{ID: headless.ExtensionID, ContractVersion: headless.ContractVersion, ProviderID: headless.ProviderID}},
		Windows:  []control.WindowSeed{{CommandID: headless.CommandID, RetryWindowMS: headless.RetryWindowMS}},
	}); e != nil {
		return nil, e
	}
	h.gate = core.NewAdmission(h.raw)
	h.primary, e = h.gate.Attach("primary", h.raw)
	if e != nil {
		return nil, e
	}
	if e = h.registerWindow(ctx, h.raw); e != nil {
		return nil, e
	}
	if e = h.startData(ctx); e != nil {
		return nil, e
	}
	if v.RuntimePin != "" {
		if e = h.startWeb(ctx, listen, init); e != nil {
			return nil, e
		}
	}
	ready = true
	return h, nil
}
func (h *Host) close() {
	h.closeWeb()
	h.closeData()
	if h.raw != nil {
		_ = h.raw.Close()
	}
	if h.lock != nil {
		_ = h.lock.Close()
	}
}

func Serve(ctx context.Context, root, listen string, out io.Writer) error {
	configPath := filepath.Join(root, "workspace.json")
	f, e := os.Open(configPath)
	if e != nil {
		return invalid("bootstrap")
	}
	raw, e := io.ReadAll(io.LimitReader(f, 65537))
	f.Close()
	var config Config
	if e != nil || len(raw) > 65536 || jsonwire.StrictDecode(raw, &config) != nil {
		return invalid("bootstrap")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	h, e := open(ctx, root, config, false, listen)
	if e != nil {
		return normalize(e)
	}
	h.stop = cancel
	l, e := h.lock.Listen()
	if e != nil {
		h.close()
		return e
	}
	controlServer := controlwire.NewServer(drainingListener{l, ctx}, h.handle)
	done := make(chan error, 3)
	go func() { done <- controlServer.Serve(ctx) }()
	h.serveWeb(ctx, done)
	workers := h.workers(ctx)
	if e = json.NewEncoder(out).Encode(h.status(ctx)); e == nil {
		select {
		case e = <-done:
		case <-ctx.Done():
		}
	}
	cancel()
	return errors.Join(e, h.shutdown(controlServer, workers, 5*time.Second))
}
