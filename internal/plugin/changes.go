//go:build fons_wasm

// Package plugin coordinates the optional processor profile. The composition
// root supplies both the owner rules and its SQLite control repository.
package plugin

import (
	"bytes"
	"encoding/json"
	"maps"
	"math"
	"strconv"
	"strings"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/plugin/artifact"
	"fons.dev/fons/internal/plugin/wasm"
)

type Spec struct {
	Profile        artifact.Profile
	Builtin        func(json.RawMessage) (json.RawMessage, error)
	Validate       func(snapshot, result json.RawMessage, plan *wasm.Plan) error
	ValidateConfig func(json.RawMessage) error
	ValidateGrant  func(control.Grant) error
	Allows         func(control.Grant, json.RawMessage, json.RawMessage) bool
}

type change struct {
	Action      string          `json:"action"`
	OperationID string          `json:"operation_id"`
	PluginID    string          `json:"plugin_id"`
	From        string          `json:"from_release"`
	UpgradeID   string          `json:"upgrade_operation_id"`
	Directory   string          `json:"directory"`
	Release     string          `json:"release"`
	Expected    string          `json:"expected_revision"`
	Mode        string          `json:"mode"`
	Providers   []string        `json:"providers"`
	Grants      []control.Grant `json:"grants"`
	Config      json.RawMessage `json:"config"`
}

func invalidChange() error { return fault.New("INVALID_ARGUMENT", "plugin.change") }
func conflict() error      { return fault.New("CONFLICT", "plugin.revision") }
func denied() error        { return fault.New("FORBIDDEN", "plugin.query-denied") }

// Distinct allowed field sets keep a release install, a grant, and selection
// separate even when callers send empty, null or default-valued extra fields.
func (m *Manager) parse(raw json.RawMessage) (change, control.PluginChange, error) {
	var c change
	var op control.PluginChange
	if len(raw) > 65536 || jsonwire.StrictDecode(raw, &c) != nil || c.OperationID == "" || len(c.OperationID) > 128 || strings.ContainsRune(c.OperationID, 0) {
		return c, op, invalidChange()
	}
	keys := map[string]string{
		"install":   "plugin_id directory release",
		"activate":  "plugin_id release expected_revision",
		"upgrade":   "plugin_id from_release release expected_revision",
		"rollback":  "plugin_id from_release release expected_revision upgrade_operation_id",
		"disable":   "plugin_id expected_revision",
		"grant":     "plugin_id grants expected_revision",
		"configure": "plugin_id config expected_revision",
		"bind":      "mode providers expected_revision",
	}
	required, ok := keys[c.Action]
	if !ok {
		return c, op, invalidChange()
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return c, op, invalidChange()
	}
	names := strings.Fields(required)
	if len(fields) != len(names)+2 {
		return c, op, invalidChange()
	}
	for _, name := range names {
		if fields[name] == nil {
			return c, op, invalidChange()
		}
	}
	op.OperationID, op.Action, op.Target = c.OperationID, c.Action, c.PluginID
	if c.Action == "bind" {
		op.Target = m.spec.Profile.Extension.ID
		if !validBinding(c.Mode, c.Providers) {
			return c, op, invalidChange()
		}
	} else if !artifact.ValidID(c.PluginID) || c.PluginID == m.spec.Profile.Builtin {
		return c, op, invalidChange()
	}
	if c.Action == "upgrade" || c.Action == "rollback" {
		if !artifact.ValidRelease(c.From) || !artifact.ValidRelease(c.Release) || c.From == c.Release {
			return c, op, invalidChange()
		}
		if c.Action == "rollback" && (c.UpgradeID == "" || len(c.UpgradeID) > 128 || strings.ContainsRune(c.UpgradeID, 0)) {
			return c, op, invalidChange()
		}
		op.Switch = &control.ReleaseSwitch{PluginID: c.PluginID, From: c.From, To: c.Release, UpgradeID: c.UpgradeID}
	}
	if (c.Action == "activate" || c.Action == "install") && !artifact.ValidRelease(c.Release) {
		return c, op, invalidChange()
	}
	if c.Action != "install" {
		n, err := strconv.ParseInt(c.Expected, 10, 64)
		if err != nil || n <= 0 || n == math.MaxInt64 || strconv.FormatInt(n, 10) != c.Expected {
			return c, op, invalidChange()
		}
		op.Expected = n
	}
	if c.Action == "grant" {
		if err := m.spec.validateGrants(c.Grants); err != nil {
			return c, op, err
		}
	}
	if c.Action == "configure" {
		if len(c.Config) > 2048 || m.spec.ValidateConfig(c.Config) != nil {
			return c, op, invalidChange()
		}
	}
	var err error
	op.Digest, err = jsonwire.Digest(raw)
	return c, op, err
}

func (spec Spec) validateGrants(grants []control.Grant) error {
	// This owner exports one versioned query and one scope policy per grant.
	if grants == nil || len(grants) > 1 {
		return invalidChange()
	}
	for _, g := range grants {
		if g.QueryID != spec.Profile.Query.ID || g.Version != spec.Profile.Query.Version || spec.ValidateGrant(g) != nil {
			return invalidChange()
		}
	}
	return nil
}

func validBinding(mode string, ids []string) bool {
	if len(ids) < 1 || len(ids) > 8 || mode != "single" && mode != "pipeline" || mode == "single" && len(ids) != 1 {
		return false
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] || !artifact.ValidID(id) {
			return false
		}
		seen[id] = true
	}
	return true
}

func (m *Manager) project(current control.Registry, c change, op control.PluginChange) (control.Registry, error) {
	next := current
	next.Plugins = maps.Clone(current.Plugins)
	p, exists := next.Plugins[c.PluginID]
	switch c.Action {
	case "bind":
		if current.Binding.Revision != op.Expected {
			return next, conflict()
		}
		next.Binding.Mode = c.Mode
		next.Binding.Providers = c.Providers
		next.Binding.Revision++
		return next, nil
	case "install":
		if !exists {
			if len(next.Plugins) >= 8 {
				return next, fault.New("RESOURCE_EXHAUSTED", "plugin.provider-limit")
			}
			next.Plugins[c.PluginID] = control.Plugin{ID: c.PluginID, Desired: "disabled", Release: c.Release, Revision: 1,
				ConfigRevision: 1, Config: json.RawMessage(`{}`), GrantRevision: 1, Grants: []control.Grant{}}
		}
		return next, nil
	}
	if !exists {
		return next, fault.New("NOT_FOUND", "plugin.missing")
	}
	switch c.Action {
	case "activate", "disable", "upgrade", "rollback":
		if p.Revision != op.Expected || op.Switch != nil && (p.Desired != "enabled" || p.Release != c.From) {
			return next, conflict()
		}
		p.Revision++
		if c.Action == "disable" {
			p.Desired = "disabled"
		} else {
			p.Desired = "enabled"
			p.Release = c.Release
		}
	case "grant":
		if p.GrantRevision != op.Expected {
			return next, conflict()
		}
		p.GrantRevision++
		p.Grants = c.Grants
	case "configure":
		if p.ConfigRevision != op.Expected {
			return next, conflict()
		}
		p.ConfigRevision++
		p.Config = c.Config
	default:
		return next, invalidChange()
	}
	next.Plugins[p.ID] = p
	return next, nil
}

func emptyConfig(b json.RawMessage) bool {
	data, err := jsonwire.Canonical(b)
	return err == nil && bytes.Equal(data, []byte("{}"))
}
