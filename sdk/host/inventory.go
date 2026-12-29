package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/lifecycle"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
	fons "fons.dev/fons/sdk/go"
)

var (
	identifier = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9._-]{0,126}$`)
	version    = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)
	releasePin = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// The preview never re-enables a module within a Host. Keep the actual
// startup order so a final shutdown can also drain retained providers.
type module struct {
	m       fons.Module
	health  *moduleHealth
	started *[]*module
	scope   *lifecycle.Scope
	stop    sync.Once
	err     error
}

func (m *module) Register(r lifecycle.Registrar) error {
	if err := r.Service(lifecycle.ServiceDeclaration{ID: m.m.ID, Version: m.m.Version}); err != nil {
		return err
	}
	for _, d := range m.m.Requires {
		if err := r.Dependency(lifecycle.Dependency{ServiceID: d.ID, Version: d.Version}); err != nil {
			return err
		}
	}
	return nil
}
func (m *module) Start(ctx context.Context, r lifecycle.Runtime) error {
	m.scope = r.Scope()
	*m.started = append(*m.started, m)
	if m.m.Start == nil {
		return nil
	}
	return m.m.Start(ctx, &resources{ctx: ctx, scope: m.scope, health: m.health})
}
func (m *module) Stop(ctx context.Context) error {
	if m.m.Stop == nil {
		return nil
	}
	m.stop.Do(func() { m.err = m.m.Stop(ctx) })
	return m.err
}

type inventory struct {
	control.Seed
	health        moduleHealth
	migrations    []storage.Migration
	commands      []command
	manager       *lifecycle.Manager
	started       []*module
	attach        func(context.Context, *Host) error
	extraBindings func(context.Context, storage.Tx) (int, error)
}

type contract struct {
	Command, Query, Version, Access string
	RetryMS                         int64 `json:"retry_ms,string"`
}
type manifest struct {
	Revision uint32            `json:"application_revision,string"`
	Schema   int               `json:"schema"`
	Requires []fons.Dependency `json:"requires"`
	Commands []contract        `json:"commands"`
}

func artifact() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	hash := sha256.New()
	if _, err = io.Copy(hash, f); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(hash.Sum(nil)), nil
}

func unsupported(reason string) error { return fault.New("UNSUPPORTED_VERSION", "assembly."+reason) }

func register(c Config) (*inventory, error) {
	if c.SDK != fons.SDK && c.SDK != "go/preview.1" {
		return nil, unsupported("sdk")
	}
	if !identifier.MatchString(c.AppID) || c.Database == "" || c.Revision == 0 || c.Authenticate == nil || c.Authorize == nil || len(c.Modules) == 0 || len(c.Modules) > 64 || c.UpgradeFrom != "" && (c.Create || !releasePin.MatchString(c.UpgradeFrom)) {
		return nil, fault.New("INVALID_ARGUMENT", "assembly.configuration")
	}
	i := &inventory{migrations: sqlite.ControlMigrations()}
	var defs []lifecycle.Definition
	seen := map[string]bool{}
	bytesLeft := 4 << 20
	for _, m := range c.Modules {
		if !identifier.MatchString(m.ID) || strings.HasPrefix(m.ID, "fons.") || !version.MatchString(m.Version) || len(m.Migrations) > 256 || len(m.Requires) > 64 || len(m.Commands) > 64 {
			return nil, fault.New("INVALID_ARGUMENT", "assembly.module")
		}
		defs = append(defs, lifecycle.Definition{ID: m.ID, Module: &module{m: m, started: &i.started, health: &i.health}, Required: true})
		for n, script := range m.Migrations {
			bytesLeft -= len(script)
			if len(script) > 1<<20 || bytesLeft < 0 || strings.TrimSpace(script) == "" {
				return nil, fault.New("INVALID_ARGUMENT", "assembly.migration")
			}
			i.migrations = append(i.migrations, storage.Migration{Owner: m.ID, ID: fmt.Sprintf("%04d", n+1), SQL: script})
		}
		meta := manifest{Revision: c.Revision, Schema: len(m.Migrations), Requires: m.Requires}
		for _, v := range m.Commands {
			if !identifier.MatchString(v.ID) || !identifier.MatchString(v.QueryID) || v.ID == v.QueryID || seen[v.ID] || seen[v.QueryID] || !version.MatchString(v.Version) || v.Access != "deployment" || v.RetryWindow < time.Second || v.RetryWindow > 30*24*time.Hour || v.RetryWindow%time.Millisecond != 0 || v.Validate == nil || v.ValidateTarget == nil || v.Plan == nil || v.Repository.Project == nil || v.Repository.Apply == nil {
				return nil, fault.New("INVALID_ARGUMENT", "assembly.command")
			}
			seen[v.ID], seen[v.QueryID] = true, true
			i.commands = append(i.commands, command{v, m.ID})
			meta.Commands = append(meta.Commands, contract{v.ID, v.QueryID, v.Version, v.Access, v.RetryWindow.Milliseconds()})
			i.Bindings = append(i.Bindings, control.BindingSeed{ID: v.ID, ContractVersion: v.Version, ProviderID: m.ID})
			i.Windows = append(i.Windows, control.WindowSeed{CommandID: v.ID, RetryWindowMS: v.RetryWindow.Milliseconds()})
		}
		raw, err := json.Marshal(meta)
		if err != nil {
			return nil, err
		}
		i.Modules = append(i.Modules, control.ModuleSeed{ID: m.ID, ContractVersion: m.Version, Config: raw})
	}
	var err error
	i.manager, err = lifecycle.New(defs)
	if err != nil {
		return nil, fault.New("DEPENDENCY_BLOCKED", "assembly.graph")
	}
	pin, err := artifact()
	if err != nil {
		return nil, err
	}
	if c.UpgradeFrom == pin {
		return nil, unsupported("same-release")
	}
	for n := range i.Modules {
		i.Modules[n].Release = pin
	}
	return i, nil
}

// Validate every required control row before running DDL. Seed is only for
// creation. In particular a lost idempotency window must never be regenerated.
func (i *inventory) verify(ctx context.Context, db storage.Database, repo *sqlite.ControlRepository, c Config) error {
	if err := sqlite.ControlCompatible(ctx, db); err != nil {
		return unsupported("control")
	}
	pending, err := repo.PendingOperations(ctx)
	if err != nil || len(pending) != 0 {
		return unsupported("pending")
	}
	rows, err := repo.Modules(ctx)
	if err != nil || len(rows) != len(i.Modules) {
		return unsupported("inventory")
	}
	byID := map[string]control.Module{}
	for _, m := range rows {
		byID[m.ID] = m
	}
	return db.Read(ctx, func(ctx context.Context, tx storage.Tx) error {
		extra := 0
		if i.extraBindings != nil {
			n, err := i.extraBindings(ctx, tx)
			if err != nil {
				return err
			}
			extra = n
		}
		for table, want := range map[string]int{"module_selections": len(rows), "module_configs": len(rows), "extension_bindings": len(i.Bindings) + extra, "fons_idempotency_windows": len(i.Windows)} {
			var count int
			if tx.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&count) != nil || count != want {
				return unsupported("counts")
			}
		}
		// Appending all owner migrations happens in one transaction.
		// Across changed owners the ledger is entirely old or entirely new.
		var before, after bool
		for _, want := range i.Modules {
			got := byID[want.ID]
			prev := want.Release
			if c.UpgradeFrom != "" {
				prev = c.UpgradeFrom
			}
			if got.Release != prev || got.ContractVersion != want.ContractVersion || got.Desired != "enabled" || got.Revision != got.ConfigRevision {
				return unsupported("release")
			}
			var old, next manifest
			if json.Unmarshal(got.Config, &old) != nil || json.Unmarshal(want.Config, &next) != nil {
				return unsupported("configuration")
			}
			previous, err := json.Marshal(old)
			if err != nil || !bytes.Equal(previous, got.Config) {
				return unsupported("configuration")
			}
			var n int
			if tx.QueryRow(ctx, `SELECT count(*) FROM schema_migrations WHERE app_id=? AND source_id='primary' AND owner=? AND state='applied'`, c.AppID, want.ID).Scan(&n) != nil {
				return unsupported("ledger")
			}
			if c.UpgradeFrom == "" {
				if old.Schema != n {
					return unsupported("ledger")
				}
			} else {
				// A crash between the all-owner migration transaction and selection
				// can leave the complete new ledger with the previous release selected.
				if old.Revision == 0 || old.Revision+1 != next.Revision || old.Schema < 0 || old.Schema > next.Schema || n != old.Schema && n != next.Schema {
					return unsupported("transition")
				}
				if old.Schema != next.Schema {
					before = before || n == old.Schema
					after = after || n == next.Schema
					if before && after {
						return unsupported("ledger")
					}
				}
				old.Revision, old.Schema = next.Revision, next.Schema
			}
			normalized, _ := json.Marshal(old)
			if !bytes.Equal(normalized, want.Config) {
				return unsupported("contracts")
			}
		}
		for j, b := range i.Bindings {
			var contract, provider string
			if tx.QueryRow(ctx, `SELECT contract_version,provider_id FROM extension_bindings WHERE app_id=? AND extension_id=? AND revision=1`, c.AppID, b.ID).Scan(&contract, &provider) != nil || contract != b.ContractVersion || provider != b.ProviderID {
				return unsupported("binding")
			}
			window, err := repo.Window(ctx, tx, b.ID)
			if err != nil || window.RetryWindowMS != i.Windows[j].RetryWindowMS {
				return unsupported("window")
			}
		}
		return nil
	})
}

func (i *inventory) prepare(ctx context.Context, db storage.Database, c Config) error {
	repo := sqlite.NewControl(db)
	if !c.Create {
		if err := i.verify(ctx, db, repo, c); err != nil {
			return err
		}
	}
	epoch := db.Ownership().HostEpoch
	if err := db.Migrate(ctx, epoch, i.migrations); err != nil {
		return err
	}
	if c.Create {
		return repo.Seed(ctx, i.Seed)
	}
	if c.UpgradeFrom == "" {
		return nil
	}
	return db.Write(ctx, epoch, func(ctx context.Context, tx storage.Tx) error {
		now := time.Now().UnixMilli()
		for _, m := range i.Modules {
			res, err := tx.Exec(ctx, `UPDATE module_selections SET release=?,revision=revision+1,updated_at=? WHERE app_id=? AND module_id=? AND release=? AND desired='enabled'`, m.Release, now, c.AppID, m.ID, c.UpgradeFrom)
			if err != nil {
				return err
			}
			if n, e := res.RowsAffected(); e != nil || n != 1 {
				return unsupported("selection")
			}
			res, err = tx.Exec(ctx, `UPDATE module_configs SET config_json=?,revision=revision+1,updated_at=? WHERE app_id=? AND module_id=?`, string(m.Config), now, c.AppID, m.ID)
			if err != nil {
				return err
			}
			if n, e := res.RowsAffected(); e != nil || n != 1 {
				return unsupported("config")
			}
		}
		return nil
	})
}
