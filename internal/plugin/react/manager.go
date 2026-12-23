//go:build fons_web && (linux || windows)

package react

import (
	"bytes"
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"sort"
	"strconv"
	"sync/atomic"
	"time"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/plugin/artifact"
	"fons.dev/fons/internal/storage"
)

//go:embed registry.sql
var registrySQL string

const Retention = 24 * time.Hour

func Migrations() []storage.Migration {
	return []storage.Migration{
		{Owner: "fons.ui", ID: "0001", SQL: registrySQL},
		{Owner: "fons.ui", ID: "0002", SQL: `ALTER TABLE plugin_releases ADD COLUMN retained_until BIGINT NOT NULL DEFAULT 0 CHECK(retained_until>=0);`},
	}
}

type release struct {
	flat   *artifact.Flat
	decl   declaration
	failed atomic.Bool
}
type selected struct {
	ID         string `json:"plugin_id"`
	Release    string `json:"release"`
	Generation string `json:"generation"`
	Revision   int64  `json:"revision,string"`
	Enabled    bool   `json:"enabled"`
}
type Manager struct {
	gate     *core.Admission
	primary  *core.Domain
	profile  Profile
	root     string
	runtime  *release
	releases map[string]*release
	active   map[string]selected
	now      func() time.Time
}

var operationName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

type Change struct {
	OperationID string `json:"operation_id"`
	Action      string `json:"action"`
	PluginID    string `json:"plugin_id"`
	Release     string `json:"release"`
	Expected    int64  `json:"expected_revision,string"`
	Path        string `json:"path,omitempty"`
}
type Status struct {
	ID       string `json:"plugin_id"`
	Release  string `json:"release"`
	Current  bool   `json:"current"`
	Revision int64  `json:"revision,string"`
	State    string `json:"state"`
	Retained int64  `json:"retained_until_ms,string,omitempty"`
}

func Open(ctx context.Context, gate *core.Admission, primary *core.Domain, p Profile, root, runtimeDir, pin string) (*Manager, error) {
	if !artifact.IsRelease(pin) || len(p.Slots) == 0 || len(p.APIs) == 0 {
		return nil, bad("runtime-configuration")
	}
	var host *artifact.Flat
	var e error
	if runtimeDir != "" {
		host, e = artifact.ReadFlat(ctx, runtimeDir, pin)
	} else {
		host, e = artifact.LoadFlat(ctx, root, pin)
	}
	if e != nil {
		return nil, e
	}
	if e = checkRuntime(host); e != nil {
		return nil, e
	}
	if runtimeDir != "" {
		if e = host.Publish(ctx, root); e != nil {
			return nil, e
		}
	}
	host.Compact()
	m := &Manager{now: time.Now, gate: gate, primary: primary, profile: p, root: root, runtime: &release{flat: host}, releases: map[string]*release{}, active: map[string]selected{}}
	if e = m.restore(ctx); e != nil {
		return nil, e
	}
	return m, nil
}

func (m *Manager) restore(ctx context.Context) error {
	type item struct{ id, pin, metadata, index string }
	var all []item
	app := m.primary.AppID()
	err := m.primary.Read(ctx, func(c context.Context, tx storage.Tx) error {
		rs, e := tx.Query(c, `SELECT plugin_id,release,manifest_json,integrity_json FROM plugin_releases WHERE app_id=? ORDER BY plugin_id,release LIMIT 33`, app)
		if e != nil {
			return e
		}
		defer rs.Close()
		for rs.Next() {
			var v item
			if e = rs.Scan(&v.id, &v.pin, &v.metadata, &v.index); e != nil {
				return e
			}
			if !validID(v.id) || !artifact.IsRelease(v.pin) || len(all) >= 32 {
				return storage.ErrMigration
			}
			all = append(all, v)
		}
		if e = rs.Err(); e != nil {
			return e
		}
		rows, e := tx.Query(c, `SELECT plugin_id,selected_release,revision,desired FROM plugin_activations WHERE app_id=?`, app)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			s := selected{Generation: core.Identity()}
			var desired string
			if e = rows.Scan(&s.ID, &s.Release, &s.Revision, &desired); e != nil {
				return e
			}
			s.Enabled = desired == "enabled"
			m.active[s.ID] = s
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	// No file I/O inside SQL. Unreadable optional plugins remain individually
	// blocked, while their durable selection can still be rolled back.
	for _, v := range all {
		r := &release{decl: declaration{ID: v.id}}
		flat, e := artifact.LoadFlat(ctx, m.root, v.pin)
		if e == nil && bytes.Equal(flat.Bytes("plugin.json"), []byte(v.metadata)) && bytes.Equal(flat.Bytes("integrity.json"), []byte(v.index)) {
			if decl, e := checkPlugin(flat, v.id, m.profile); e == nil {
				r.decl = decl
				r.flat = flat
				flat.Compact()
			}
		}
		r.failed.Store(r.flat == nil)
		m.releases[v.pin] = r
	}
	return m.primary.Update(ctx, func(c context.Context, tx storage.Tx) error {
		// Pre-window inventories get a full compatibility interval on upgrade.
		if _, err := tx.Exec(c, `UPDATE plugin_releases SET retained_until=? WHERE app_id=? AND retained_until=0`, m.now().Add(Retention).UnixMilli(), app); err != nil {
			return err
		}
		for _, s := range m.active {
			r := m.releases[s.Release]
			if r == nil || r.decl.ID != s.ID {
				return storage.ErrMigration
			}
			if err := m.observe(c, tx, s, r); err != nil {
				return err
			}
		}
		return nil
	})
}
func (m *Manager) observe(c context.Context, tx storage.Tx, s selected, r *release) error {
	state := "ready"
	var code any
	if !s.Enabled {
		state = "stopped"
	} else if r.failed.Load() {
		state = "blocked"
		code = "DEPENDENCY_BLOCKED"
	}
	_, err := tx.Exec(c, `INSERT INTO plugin_observations(app_id,plugin_id,release,host_epoch,generation,state,applied_selection_revision,error_code,updated_at) VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(app_id,plugin_id) DO UPDATE SET release=excluded.release,host_epoch=excluded.host_epoch,generation=excluded.generation,state=excluded.state,applied_selection_revision=excluded.applied_selection_revision,error_code=excluded.error_code,updated_at=excluded.updated_at`, m.primary.AppID(), s.ID, s.Release, m.primary.Ownership().HostEpoch, s.Generation, state, s.Revision, code, time.Now().UnixMilli())
	return err
}

func (m *Manager) Apply(ctx context.Context, v Change) error {
	if !validID(v.PluginID) || !operationName.MatchString(v.OperationID) || !artifact.IsRelease(v.Release) || v.Expected < 0 || v.Expected == math.MaxInt64 || v.Action != "install" && v.Action != "activate" && v.Action != "disable" && v.Action != "retire" ||
		(v.Action == "install") != (v.Path != "") || v.Action == "install" && v.Expected != 0 {
		return bad("change")
	}
	path := v.Path
	v.Path = ""
	digest, err := jsonwire.Digest(v)
	if err != nil {
		return err
	}
	app := m.primary.AppID()
	return m.gate.Exclusive(ctx, func(c context.Context) error {
		var recorded string
		e := m.primary.Read(c, func(x context.Context, tx storage.Tx) error {
			return tx.QueryRow(x, `SELECT request_digest FROM runtime_operations WHERE app_id=? AND operation_id=?`, app, v.OperationID).Scan(&recorded)
		})
		if e == nil {
			if recorded == digest {
				return nil
			}
			return fault.New("CONFLICT", "operation.digest")
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		current := m.active[v.PluginID]
		r := m.releases[v.Release]
		var flat *artifact.Flat
		if v.Action == "install" {
			if r == nil && len(m.releases) >= 31 {
				return fault.New("RESOURCE_EXHAUSTED", "plugin.release-limit")
			}
			flat, e = artifact.ReadFlat(c, path, v.Release)
			if e != nil {
				return e
			}
			manifest, err := checkPlugin(flat, v.PluginID, m.profile)
			if err != nil {
				return err
			}
			if e = flat.Publish(c, m.root); e != nil {
				return e
			}
			r = &release{flat: flat, decl: manifest}
		} else {
			if current.Revision != v.Expected {
				return fault.New("CONFLICT", "web.activation-revision")
			}
			if r == nil || r.decl.ID != v.PluginID {
				return fault.New("NOT_FOUND", "web.release")
			}
			if v.Action == "retire" {
				if current.Release == v.Release {
					return fault.New("CONFLICT", "web.release-in-use")
				}
			} else if v.Action == "disable" {
				if !current.Enabled || current.Release != v.Release {
					return fault.New("CONFLICT", "web.selection")
				}
			} else {
				flat, e = artifact.LoadFlat(c, m.root, v.Release)
				if e != nil {
					return e
				}
				decl, e := checkPlugin(flat, v.PluginID, m.profile)
				if e != nil {
					return e
				}
				r = &release{flat: flat, decl: decl}
			}
		}
		next := selected{ID: v.PluginID, Release: v.Release, Enabled: v.Action == "activate", Generation: core.Identity(), Revision: v.Expected + 1}
		e = m.primary.Update(c, func(x context.Context, tx storage.Tx) error {
			now := m.now().UnixMilli()
			until := now + Retention.Milliseconds()
			if v.Action == "install" {
				_, err := tx.Exec(x, `INSERT INTO plugin_releases(app_id,plugin_id,release,version,manifest_json,integrity_json,artifact_ref,source_policy_ref,published_at,retained_until) VALUES(?,?,?,?,?,?,?,'local-pinned',?,?) ON CONFLICT DO NOTHING`, app, v.PluginID, v.Release, r.decl.Version, string(flat.Bytes("plugin.json")), string(flat.Bytes("integrity.json")), v.Release[7:], now, until)
				if err != nil {
					return err
				}
			} else if v.Action == "retire" {
				result, e := tx.Exec(x, `DELETE FROM plugin_releases WHERE app_id=? AND plugin_id=? AND release=? AND retained_until>0 AND retained_until<=? AND NOT EXISTS(SELECT 1 FROM plugin_activations WHERE app_id=? AND selected_release=?)`, app, v.PluginID, v.Release, now, app, v.Release)
				if e != nil {
					return e
				}
				if n, e := result.RowsAffected(); e != nil || n != 1 {
					return fault.New("CONFLICT", "web.retention")
				}
			} else {
				if current.Release != "" && current.Release != next.Release {
					// Never shorten an existing window under clock rollback.
					if _, e := tx.Exec(x, `UPDATE plugin_releases SET retained_until=? WHERE app_id=? AND release=? AND retained_until<?`, until, app, current.Release, until); e != nil {
						return e
					}
				}
				if err := m.selectRelease(x, tx, next, r); err != nil {
					return err
				}
			}
			raw, _ := json.Marshal(v)
			_, err := tx.Exec(x, `INSERT INTO runtime_operations(app_id,operation_id,kind,target_id,request_digest,expected_revision,state,step,target_json,created_at,updated_at) VALUES(?,?,?,?,?,?,'succeeded','effective',?,?,?)`, app, v.OperationID, "web."+v.Action, v.PluginID, digest, v.Expected, string(raw), now, now)
			return err
		})
		if e != nil {
			if fault.Public(e).Code == "COMMIT_UNKNOWN" {
				m.gate.Block()
			}
			return e
		}
		if v.Action == "retire" {
			delete(m.releases, v.Release)
			return nil
		}
		if flat != nil {
			flat.Compact()
		}
		m.releases[v.Release] = r
		if v.Action != "install" {
			m.active[v.PluginID] = next
		}
		return nil
	})
}

// One activation revision governs all the plugin's slot assignments. Slot
// revisions never go backwards, even when the selected release is older.
func (m *Manager) selectRelease(c context.Context, tx storage.Tx, s selected, r *release) error {
	app, now := m.primary.AppID(), time.Now().UnixMilli()
	desired := "disabled"
	if s.Enabled {
		desired = "enabled"
	}
	var result sql.Result
	var e error
	if s.Revision == 1 {
		result, e = tx.Exec(c, `INSERT INTO plugin_activations(app_id,plugin_id,selected_release,desired,revision,updated_at) VALUES(?,?,?,?,1,?) ON CONFLICT DO NOTHING`, app, s.ID, s.Release, desired, now)
	} else {
		result, e = tx.Exec(c, `UPDATE plugin_activations SET selected_release=?,desired=?,revision=revision+1,updated_at=? WHERE app_id=? AND plugin_id=? AND revision=?`, s.Release, desired, now, app, s.ID, s.Revision-1)
	}
	if e != nil {
		return e
	}
	if n, e := result.RowsAffected(); e != nil || n != 1 {
		return fault.New("CONFLICT", "web.activation-revision")
	}
	slots := map[string]bool{}
	if s.Enabled {
		for _, item := range r.decl.Contributions {
			id := item.Contract.ID
			slots[id] = true
			result, e = tx.Exec(c, `INSERT INTO extension_bindings(app_id,extension_id,contract_version,provider_id,revision,updated_at) VALUES(?,?,?,?,1,?) ON CONFLICT(app_id,extension_id) DO UPDATE SET provider_id=excluded.provider_id,contract_version=excluded.contract_version,revision=extension_bindings.revision+1,updated_at=excluded.updated_at WHERE (extension_bindings.provider_id=excluded.provider_id OR extension_bindings.provider_id='unbound') AND extension_bindings.revision<?`, app, id, item.Contract.Version, s.ID, now, int64(math.MaxInt64))
			if e != nil {
				return e
			}
			if n, e := result.RowsAffected(); e != nil || n != 1 {
				return fault.New("CONFLICT", "web.slot-occupied")
			}
		}
	}
	for id := range m.profile.Slots {
		if slots[id] {
			continue
		}
		if _, e = tx.Exec(c, `UPDATE extension_bindings SET provider_id='unbound',revision=revision+1,updated_at=? WHERE app_id=? AND extension_id=? AND provider_id=?`, now, app, id, s.ID); e != nil {
			return e
		}
	}
	return m.observe(c, tx, s, r)
}

func (m *Manager) Status(c context.Context) (out []Status, err error) {
	out = []Status{}
	err = m.gate.Shared(c, func(ctx context.Context) error {
		retained, err := m.windows(ctx)
		if err != nil {
			return err
		}
		for pin, r := range m.releases {
			s := m.active[r.decl.ID]
			v := Status{ID: r.decl.ID, Release: pin, Current: s.Release == pin, Revision: s.Revision, State: "installed"}
			if !v.Current {
				v.Retained = retained[pin]
			}
			if v.Current {
				v.State = "stopped"
				if s.Enabled {
					v.State = "ready"
				}
			}
			if r.failed.Load() {
				v.State = "blocked"
			}
			out = append(out, v)
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Release < out[j].Release })
	return
}

func assetURL(release, name string) string       { return "/assets/plugins/" + release + "/" + name }
func (m *Manager) RuntimeURL(name string) string { return assetURL(m.runtime.flat.Release(), name) }
func (m *Manager) Asset(ctx context.Context, pin, name string) (data []byte, err error) {
	err = m.gate.Shared(ctx, func(context.Context) error {
		var r *release
		if pin == m.runtime.flat.Release() {
			r = m.runtime
		} else {
			r = m.releases[pin]
		}
		if r == nil || r.failed.Load() {
			return fault.New("NOT_FOUND", "web.asset")
		}
		var e error
		data, e = r.flat.Asset(m.root, name)
		if e != nil && fault.Public(e).Code != "NOT_FOUND" {
			r.failed.Store(true)
			data = nil
			return fault.New("DEPENDENCY_BLOCKED", "web.corrupt-asset")
		}
		return e
	})
	return
}

func (m *Manager) Manifest(ctx context.Context, session string, sourceRevision int64) (out Manifest, err error) {
	err = m.gate.Shared(ctx, func(c context.Context) error {
		if m.runtime.failed.Load() || sourceRevision <= 0 {
			return fault.New("NOT_READY", "web.runtime")
		}
		imp := map[string]string{}
		for k, v := range shared {
			imp[k] = m.RuntimeURL(v)
		}
		out = Manifest{Schema: "fons.ui-manifest/v1", App: m.primary.AppID(), APIs: m.profile.APIs, Shared: Runtime{versions, imp}, Plugins: []Plugin{}}
		if err := m.primary.Read(c, func(x context.Context, tx storage.Tx) error {
			for _, s := range m.active {
				r := m.releases[s.Release]
				if !s.Enabled || r == nil || r.failed.Load() {
					continue
				}
				p := Plugin{ID: s.ID, Release: s.Release, Generation: s.Generation}
				for _, item := range r.decl.Contributions {
					var revision int64
					if e := tx.QueryRow(x, `SELECT revision FROM extension_bindings WHERE app_id=? AND extension_id=? AND provider_id=? AND contract_version=?`, out.App, item.Contract.ID, s.ID, item.Contract.Version).Scan(&revision); e != nil {
						return e
					}
					if revision <= 0 || revision > math.MaxInt64-(sourceRevision-1) {
						return fault.New("NOT_READY", "web.binding-overflow")
					}
					styles := []string{}
					for _, name := range item.UI.Styles {
						styles = append(styles, assetURL(s.Release, name))
					}
					p.Contributions = append(p.Contributions, Contribution{item.ID, item.Contract, item.Contract.ID, revision + (sourceRevision - 1), item.UI.Component, item.UI.Props, assetURL(s.Release, item.Entry), styles})
				}
				out.Plugins = append(out.Plugins, p)
			}
			return nil
		}); err != nil {
			return err
		}
		sort.Slice(out.Plugins, func(i, j int) bool { return out.Plugins[i].ID < out.Plugins[j].ID })
		revision, e := jsonwire.Digest([]any{session, out})
		out.Revision = revision
		return e
	})
	return
}

func (m Manifest) Expect(slot string, bindings map[string]string) error {
	if len(bindings) != 1 || bindings[slot] == "" {
		return bad("expected-bindings")
	}
	for _, p := range m.Plugins {
		for _, c := range p.Contributions {
			if c.Binding == slot && bindings[slot] == strconv.FormatInt(c.Revision, 10) {
				return nil
			}
		}
	}
	return fault.New("STALE_PLAN", "web.binding")
}
