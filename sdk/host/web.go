//go:build fons_web && (linux || windows)

package host

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
	"time"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/modules/webapi"
	"fons.dev/fons/internal/plugin/react"
	"fons.dev/fons/internal/storage"
	fons "fons.dev/fons/sdk/go"
)

// WebOptions opts into one React contribution and the command's paired query.
// Address is the exact listener address bound by the trusted application.
// Runtime and Plugin are immutable sha256:... pins. Paths may be omitted on
// restart after successful local publication. Expected is the current
// activation revision on both startup and upgrade. Use zero on first install.
type WebOptions struct {
	Address, Command, Slot       string
	Runtime, RuntimePath         string
	PluginID, Plugin, PluginPath string
	Expected                     int64
}

// Web is an HTTP handler. The application owns and closes its loopback
// listener. The Host tracks active requests and cancels streams on shutdown.
type Web struct {
	host     *Host
	server   *webapi.Server
	lifetime context.Context
	requests chan struct{}
}

type Grant struct {
	Session string    `json:"session_id"`
	Token   string    `json:"token"`
	Expires time.Time `json:"expires_at"`
}

func (w *Web) Issue(ctx context.Context, name, role string) (Grant, error) {
	c, done, err := w.host.enter(ctx, w.host.management)
	if err != nil {
		return Grant{}, public(err, "")
	}
	defer done()
	g, err := w.server.Issue(c, name, role)
	if err != nil {
		return Grant{}, public(err, "")
	}
	return Grant{g.Session, g.Token, g.Expires}, nil
}
func (w *Web) Revoke(ctx context.Context, session string) error {
	c, done, err := w.host.enter(ctx, w.host.management)
	if err != nil {
		return public(err, "")
	}
	defer done()
	return public(w.server.Revoke(c, session), "")
}

func (w *Web) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	h := w.host
	h.mu.Lock()
	if h.closing || h.store.blocked.Load() || h.health.failed.Load() {
		h.mu.Unlock()
		rw.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	select {
	case w.requests <- struct{}{}:
	default:
		h.mu.Unlock()
		rw.WriteHeader(http.StatusTooManyRequests)
		return
	}
	h.active.Add(1)
	h.mu.Unlock()
	defer func() { <-w.requests; h.active.Done() }()
	ctx, cancel := context.WithCancel(r.Context())
	detach := context.AfterFunc(w.lifetime, cancel)
	defer func() { detach(); cancel() }()
	w.server.ServeHTTP(rw, r.WithContext(ctx))
}

// OpenWeb assembles a local Host and an explicit loopback handler. Existing
// applications using Open have no Web schema, grants or background activity.
func OpenWeb(ctx context.Context, c Config, v WebOptions) (*Host, *Web, error) {
	i, err := register(c)
	if err != nil {
		return nil, nil, public(err, "")
	}
	addr, e := netip.ParseAddrPort(v.Address)
	if e != nil || addr.Addr().String() != "127.0.0.1" || addr.Port() == 0 || addr.String() != v.Address ||
		!identifier.MatchString(v.Slot) || !identifier.MatchString(v.PluginID) ||
		!releasePin.MatchString(v.Runtime) || !releasePin.MatchString(v.Plugin) || v.Expected < 0 {
		return nil, nil, public(fault.New("INVALID_ARGUMENT", "assembly.web"), "")
	}
	if c.Create && v.Expected != 0 {
		return nil, nil, public(fault.New("CONFLICT", "assembly.activation"), "")
	}
	var paired command
	for _, cmd := range i.commands {
		if cmd.ID == v.Slot || cmd.QueryID == v.Slot {
			return nil, nil, public(unsupported("slot"), "")
		}
		if cmd.ID == v.Command {
			paired = cmd
		}
	}
	if paired.ID == "" || c.SDK != fons.SDK {
		return nil, nil, public(unsupported("web"), "")
	}
	w := &Web{requests: make(chan struct{}, 128)}
	i.migrations = append(i.migrations, react.Migrations()...)
	i.attach = func(ctx context.Context, h *Host) error { return w.bind(ctx, h, paired, v) }
	i.extraBindings = func(ctx context.Context, tx storage.Tx) (int, error) {
		// Headless releases may have no UI tables before their first upgrade.
		var migrations int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM schema_migrations WHERE app_id=? AND source_id='primary' AND owner='fons.ui'`, c.AppID).Scan(&migrations); err != nil {
			return 0, err
		}
		if migrations == 0 {
			if v.Expected != 0 {
				return 0, fault.New("CONFLICT", "assembly.activation")
			}
			return 0, nil
		}
		// This API publishes one slot on every activation. An upsert must never
		// re-create a lost binding or advance from a different revision.
		var active, matched int
		var revision int64
		if err := tx.QueryRow(ctx, `SELECT count(*),count(b.extension_id),COALESCE(MAX(a.revision),0) FROM plugin_activations a
 LEFT JOIN extension_bindings b ON b.app_id=a.app_id AND b.provider_id=a.plugin_id
 AND b.extension_id=? AND b.contract_version=? AND b.revision=a.revision
 AND a.plugin_id=? AND a.desired='enabled' AND a.revision>0 WHERE a.app_id=?`,
			v.Slot, paired.Version, v.PluginID, c.AppID).Scan(&active, &matched, &revision); err != nil {
			return 0, err
		}
		if active > 1 || active != matched {
			return 0, unsupported("web-binding")
		}
		// Refuse stale CAS before the offline copy advances. selectPlugin
		// still checks the installed revision immediately before activation.
		if revision != v.Expected {
			return 0, fault.New("CONFLICT", "assembly.activation")
		}
		return active, nil
	}
	h, err := open(ctx, c, i)
	if err != nil {
		return nil, nil, public(err, "")
	}
	return h, w, nil
}

// The optional registry shares the ordered primary and the existing server's
// admission gate. No plugin or session management method is a business route.
func (w *Web) bind(ctx context.Context, h *Host, cmd command, v WebOptions) error {
	gate := core.NewAdmission(h.store)
	primary, err := gate.Attach("primary", h.store)
	if err != nil {
		return err
	}
	api := react.Profile{
		APIs:  map[string]string{cmd.QueryID: cmd.Version, cmd.ID: cmd.Version},
		Slots: map[string]react.Slot{v.Slot: {Version: cmd.Version, APIs: []string{cmd.QueryID, cmd.ID}}},
	}
	registry, err := react.Open(ctx, gate, primary, api, h.lock.Database()+".web", v.RuntimePath, v.Runtime)
	if err != nil {
		return err
	}
	if err = selectPlugin(ctx, registry, v); err != nil {
		return err
	}
	// A persisted selection must still resolve its binding on restart.
	manifest, err := registry.Manifest(ctx, id(), 1)
	if err != nil {
		return err
	}
	if len(manifest.Plugins) != 1 || manifest.Plugins[0].ID != v.PluginID || manifest.Plugins[0].Release != v.Plugin ||
		len(manifest.Plugins[0].Contributions) != 1 || manifest.Plugins[0].Contributions[0].Binding != v.Slot {
		return unsupported("web-binding")
	}
	w.host = h
	w.server, err = webapi.New(gate, registry, w.api(cmd, v), v.Address)
	if err != nil {
		return err
	}
	w.lifetime, h.interrupt = context.WithCancel(context.Background())
	h.reset = w.server.Reset
	h.committed = func(name string, t json.RawMessage) {
		if name == cmd.ID {
			w.server.Committed(t)
		} else {
			// A sibling command can change several targets. Refresh from an
			// authorized snapshot instead of guessing its affected resources.
			w.server.Reset()
		}
	}
	return nil
}

func selectPlugin(ctx context.Context, m *react.Manager, v WebOptions) error {
	states, err := m.Status(ctx)
	if err != nil {
		return err
	}
	var revision int64
	installed, current := false, false
	for _, s := range states {
		if s.ID != v.PluginID {
			return unsupported("plugin-owner")
		}
		if s.Current {
			if s.State != "ready" {
				return fault.New("NOT_READY", "assembly.plugin")
			}
			current = s.Release == v.Plugin
			revision = s.Revision
		}
		if s.Release == v.Plugin && s.State == "installed" {
			installed = true
		}
	}
	if revision != v.Expected {
		return fault.New("CONFLICT", "assembly.activation")
	}
	if current {
		return nil
	}
	if !installed {
		if err = m.Apply(ctx, react.Change{Action: "install", OperationID: id(), PluginID: v.PluginID, Path: v.PluginPath, Release: v.Plugin}); err != nil {
			return err
		}
	}
	return m.Apply(ctx, react.Change{Action: "activate", OperationID: id(), PluginID: v.PluginID, Release: v.Plugin, Expected: revision})
}

func (w *Web) call(ctx context.Context, u webapi.Subject, fn func(context.Context, *core.Engine) error, command string) error {
	return w.host.call(ctx, func(context.Context) (fons.Principal, error) {
		return fons.Principal{Name: u.Name, Role: u.Role}, w.server.Check(u)
	}, func(c context.Context) error { return fn(c, w.host.commands[command]) })
}

func (w *Web) api(cmd command, v WebOptions) webapi.API {
	h := w.host
	return webapi.API{
		Command: cmd.ID, Query: cmd.QueryID, Version: cmd.Version, WriteSlot: v.Slot,
		ValidateTarget: cmd.ValidateTarget,
		Read: func(ctx context.Context, u webapi.Subject, input json.RawMessage) (r json.RawMessage, err error) {
			err = w.call(ctx, u, func(c context.Context, e *core.Engine) error {
				var er error
				r, er = e.Query(c, input)
				return er
			}, cmd.ID)
			return
		},
		Window: func(ctx context.Context, u webapi.Subject) (r core.Window, err error) {
			err = w.call(ctx, u, func(c context.Context, _ *core.Engine) error {
				if e := h.policy(cmd.ID)(c, "command", nil); e != nil {
					return e
				}
				a, e := h.repo.Window(c, nil, cmd.ID)
				if e != nil {
					return e
				}
				r = core.Window{ContractVersion: cmd.Version, WindowEpoch: a.WindowEpoch, NowMS: time.Now().UnixMilli(), RetryWindowMS: a.RetryWindowMS, RetiredBeforeMS: a.RetiredBeforeMS}
				return nil
			}, cmd.ID)
			return
		},
		Invoke: func(ctx context.Context, u webapi.Subject, op string, input json.RawMessage) (r core.Result, err error) {
			err = w.call(ctx, u, func(c context.Context, e *core.Engine) error {
				var er error
				r, er = e.Invoke(c, op, input)
				return er
			}, cmd.ID)
			return
		},
		Result: func(ctx context.Context, u webapi.Subject, op string) (r core.Result, err error) {
			err = w.call(ctx, u, func(c context.Context, e *core.Engine) error {
				receipt, er := h.repo.Receipt(c, nil, control.ReceiptKey{CommandID: cmd.ID, IdempotencyScope: scopeID, OperationID: op})
				if er != nil {
					return er
				}
				r, er = e.Result(c, op, receipt.Target)
				return er
			}, cmd.ID)
			return
		},
		SourceRevision: func(ctx context.Context) (int64, error) { return 1, h.check(ctx) },
	}
}
