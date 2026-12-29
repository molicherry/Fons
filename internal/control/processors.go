//go:build fons_wasm

package control

import (
	"context"
	"encoding/json"

	"fons.dev/fons/internal/storage"
)

// The grant revision belongs to the plugin, independently of activation,
// release, configuration, and the ordered extension binding.
type Grant struct {
	QueryID string          `json:"query_id"`
	Version string          `json:"contract_version"`
	Policy  string          `json:"scope_policy_id"`
	Params  json.RawMessage `json:"scope_params"`
}

type Plugin struct {
	ID             string          `json:"plugin_id"`
	Desired        string          `json:"desired"`
	Release        string          `json:"release"`
	Revision       int64           `json:"revision,string"`
	ConfigRevision int64           `json:"config_revision,string"`
	Config         json.RawMessage `json:"config"`
	GrantRevision  int64           `json:"grant_revision,string"`
	Grants         []Grant         `json:"grants"`
}

type Binding struct {
	ExtensionID string   `json:"extension_id"`
	Version     string   `json:"contract_version"`
	Mode        string   `json:"mode"`
	Revision    int64    `json:"revision,string"`
	Providers   []string `json:"providers"`
}

type Registry struct {
	Binding Binding           `json:"binding"`
	Plugins map[string]Plugin `json:"plugins"`
}

type Release struct {
	PluginID            string `json:"plugin_id"`
	Release             string `json:"release"`
	Version             string `json:"version"`
	Manifest, Integrity string `json:"-"`
}

type PluginObservation struct {
	ContributionID string `json:"contribution_id,omitempty"`
	Generation     string `json:"generation"`
	State          string `json:"state"`
	ErrorCode      string `json:"error_code,omitempty"`
}

// ReleaseSwitch is retained in the operation ledger for explicit reversal.
// Pins, not version strings, distinguish independently approved releases.
type ReleaseSwitch struct {
	PluginID  string `json:"target"`
	From      string `json:"from_release"`
	To        string `json:"release"`
	UpgradeID string `json:"upgrade_operation_id,omitempty"`
}

// PluginChange contains the Host-validated CAS target. The deployment path
// and grant/configuration bodies do not appear in operation status.
type PluginChange struct {
	OperationID, Action, Target, Digest string
	Expected                            int64
	Release                             *Release
	Switch                              *ReleaseSwitch
}

type ProcessorRepository interface {
	Repository
	Registry(context.Context, storage.Tx) (Registry, error)
	Releases(context.Context) ([]Release, error)
	StagePlugin(context.Context, PluginChange) error
	ApplyPlugin(context.Context, PluginChange, Registry) error
	ObservePlugins(context.Context, Registry, map[string]PluginObservation) error
}
