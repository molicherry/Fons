// Package control defines durable management and receipt contracts. SQL dialects
// and driver details belong to adapters, rather than Host or application code.
package control

import "encoding/json"

type ModuleSeed struct {
	ID, Release, ContractVersion string
	Config                       json.RawMessage
}
type BindingSeed struct{ ID, ContractVersion, ProviderID string }
type WindowSeed struct {
	CommandID     string
	RetryWindowMS int64
}
type Seed struct {
	Modules  []ModuleSeed
	Bindings []BindingSeed
	Windows  []WindowSeed
}

type Module struct {
	ID              string          `json:"module_id"`
	Desired         string          `json:"desired"`
	Release         string          `json:"release"`
	Revision        int64           `json:"revision,string"`
	ConfigRevision  int64           `json:"config_revision,string"`
	ContractVersion string          `json:"contract_version"`
	Config          json.RawMessage `json:"config"`
	Observation     *Observation    `json:"observation"`
}

type Observation struct {
	ModuleID          string `json:"module_id"`
	HostEpoch         string `json:"host_epoch"`
	Generation        string `json:"generation"`
	State             string `json:"state"`
	SelectionRevision int64  `json:"applied_selection_revision,string"`
	ConfigRevision    int64  `json:"applied_config_revision,string"`
	ErrorCode         string `json:"error_code,omitempty"`
	UpdatedAt         int64  `json:"updated_at,string"`
	// A replacement generation in the same Host term must name the generation
	// it replaces; late callbacks cannot overwrite its observation.
	ExpectedGeneration string `json:"-"`
}

type View struct {
	ModuleID          string `json:"module_id"`
	Desired           string `json:"desired"`
	SelectionRevision int64  `json:"selection_revision,string"`
	ConfigRevision    int64  `json:"config_revision,string"`
	BindingRevision   int64  `json:"binding_revision,string"`
	ProviderID        string `json:"provider_id"`
}

type SelectionVersion struct {
	ModuleID string `json:"module_id"`
	Revision int64  `json:"revision,string"`
}

type ModuleChange struct {
	OperationID      string             `json:"operation_id"`
	ModuleID         string             `json:"module_id"`
	Desired          string             `json:"desired"`
	ExpectedRevision int64              `json:"expected_revision,string"`
	Cascade          []SelectionVersion `json:"cascade,omitempty"`
	Digest           string             `json:"-"`
}

type Operation struct {
	OperationID      string          `json:"operation_id"`
	Kind             string          `json:"kind"`
	TargetID         string          `json:"target_id"`
	Digest           string          `json:"-"`
	ExpectedRevision int64           `json:"expected_revision,string"`
	State            string          `json:"state"`
	Step             string          `json:"step"`
	Target           json.RawMessage `json:"target"`
	ErrorCode        string          `json:"error_code,omitempty"`
	CreatedAt        int64           `json:"created_at,string"`
	UpdatedAt        int64           `json:"updated_at,string"`
	Effective        bool            `json:"effective"`
}

type Window struct {
	CommandID       string `json:"command_id"`
	WindowEpoch     string `json:"window_epoch"`
	RetryWindowMS   int64  `json:"retry_window_ms,string"`
	RetiredBeforeMS int64  `json:"retired_before_ms,string"`
}

type ReceiptKey struct{ CommandID, IdempotencyScope, OperationID string }
type Receipt struct {
	Key              ReceiptKey      `json:"-"`
	IssuedAt         int64           `json:"issued_at,string"`
	WindowEpoch      string          `json:"window_epoch"`
	ContractVersion  string          `json:"contract_version"`
	Digest           string          `json:"request_digest"`
	Target           json.RawMessage `json:"target"`
	Outcome          string          `json:"outcome"`
	ResultContract   string          `json:"result_contract"`
	Result           json.RawMessage `json:"result"`
	ErrorCode        string          `json:"error_code,omitempty"`
	HostEpoch        string          `json:"host_epoch"`
	SourceGeneration string          `json:"source_generation"`
	CommittedAt      int64           `json:"committed_at,string"`
	RetainUntil      int64           `json:"retain_until,string"`
}
