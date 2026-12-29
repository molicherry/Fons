// Package headless owns the fixed F1 example. It is injected into the Host by
// the composition root, rather than imported by the application-independent core.
package headless

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/storage"
)

const (
	ModuleID        = "example.transform"
	CommandID       = "example.transform.put"
	QueryID         = "example.transform.get"
	ExtensionID     = "example.transform.normalize"
	ProviderID      = "builtin.ascii"
	ContractVersion = "1.0.0"
	RetryWindowMS   = int64(86400000)
)

type Command struct{}

// The authenticated local deployment can operate on all example records.
// An application with narrower privileges supplies its own core.Policy.
func DeploymentPolicy(_ context.Context, action string, _ json.RawMessage) error {
	switch action {
	case "command", "query", "result":
		return nil
	default:
		return fault.New("FORBIDDEN", "example.action")
	}
}

func NewCommand() *Command { return &Command{} }
func (*Command) Declaration() core.Declaration {
	return core.Declaration{ID: CommandID, ContractVersion: ContractVersion, ModuleID: ModuleID, ExtensionID: ExtensionID, ProviderID: ProviderID, Access: "deployment", RetryWindowMS: RetryWindowMS}
}

type input struct {
	RecordID         string `json:"record_id"`
	ExpectedRevision string `json:"expected_revision"`
	Text             string `json:"text"`
}
type target struct {
	RecordID string `json:"record_id"`
}
type value struct {
	RecordID string `json:"record_id"`
	Text     string `json:"text"`
	Revision int64  `json:"revision,string"`
}
type plan struct {
	recordID, text string
	expected       int64
}

func (*Command) Validate(raw json.RawMessage) (core.Input, error) {
	var in input
	if err := jsonwire.Decode(raw, &in); err != nil {
		return core.Input{}, fault.New("INVALID_ARGUMENT", "example.input")
	}
	if !validID(in.RecordID) || !utf8.ValidString(in.Text) || len(in.Text) > 1024 {
		return core.Input{}, fault.New("INVALID_ARGUMENT", "example.input")
	}
	if _, err := revision(in.ExpectedRevision); err != nil {
		return core.Input{}, err
	}
	// All required fields are enforced explicitly; absence must not become the
	// zero value of text/revision after Go unmarshalling.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || len(fields) != 3 {
		return core.Input{}, fault.New("INVALID_ARGUMENT", "example.input-fields")
	}
	normalized, _ := json.Marshal(in)
	scope, _ := json.Marshal(target{in.RecordID})
	return core.Input{Normalized: normalized, Target: scope}, nil
}
func (*Command) ValidateTarget(raw json.RawMessage) (json.RawMessage, error) {
	var t target
	if err := jsonwire.Decode(raw, &t); err != nil || !validID(t.RecordID) {
		return nil, fault.New("INVALID_ARGUMENT", "example.target")
	}
	return json.Marshal(t)
}
func (c *Command) Plan(ctx context.Context, reads core.ReadServices, in core.Input) (any, error) {
	p, err := readPlan(ctx, reads, in)
	if err != nil {
		return nil, err
	}
	p.text = normalize(p.text)
	return p, nil
}
func readPlan(ctx context.Context, reads core.ReadServices, in core.Input) (plan, error) {
	var parsed input
	if err := jsonwire.Decode(in.Normalized, &parsed); err != nil {
		return plan{}, err
	}
	expected, err := revision(parsed.ExpectedRevision)
	if err != nil {
		return plan{}, err
	}
	snapshot, err := queryRecord(ctx, reads, parsed.RecordID)
	if err != nil {
		return plan{}, err
	}
	if snapshot.Revision != expected {
		return plan{}, fault.New("CONFLICT", "example.revision")
	}
	// Processing takes place after the read transaction has closed.
	return plan{recordID: parsed.RecordID, text: parsed.Text, expected: expected}, nil
}
func (*Command) Commit(ctx context.Context, repositories core.TxRepositories, opaque any, operationID string) (json.RawMessage, error) {
	p, ok := opaque.(plan)
	if !ok {
		return nil, fault.New("INVALID_ARGUMENT", "example.plan-owner")
	}
	if p.expected == math.MaxInt64 {
		return nil, fault.New("CONFLICT", "example.revision-overflow")
	}
	repository, err := repositories.Repository(ModuleID, RepositoryID)
	if err != nil {
		return nil, err
	}
	writer, ok := repository.(RecordWriter)
	if !ok {
		return nil, fault.New("UNSUPPORTED_VERSION", "example.repository")
	}
	return writer.Put(ctx, RecordMutation{RecordID: p.recordID, Text: p.text, ExpectedRevision: p.expected}, operationID)
}
func (*Command) Query(ctx context.Context, reads core.ReadServices, raw json.RawMessage) (json.RawMessage, error) {
	var t target
	if err := jsonwire.Decode(raw, &t); err != nil {
		return nil, err
	}
	out, err := queryRecord(ctx, reads, t.RecordID)
	if err != nil {
		return nil, err
	}
	if !out.Exists {
		return nil, fault.New("NOT_FOUND", "example.record")
	}
	return json.Marshal(value{out.RecordID, out.Text, out.Revision})
}
func validID(s string) bool {
	return len(s) > 0 && len(s) <= 255 && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}
func revision(s string) (int64, error) {
	if s == "" || len(s) > 1 && s[0] == '0' {
		return 0, fault.New("INVALID_ARGUMENT", "example.revision-format")
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, fault.New("INVALID_ARGUMENT", "example.revision-format")
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fault.New("INVALID_ARGUMENT", "example.revision-format")
	}
	return n, nil
}
func normalize(s string) string {
	b := []byte(strings.Trim(s, " "))
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - 'a' + 'A'
		}
	}
	return string(b)
}

func Migrations() []storage.Migration {
	return []storage.Migration{{Owner: ModuleID, ID: "0001", SQL: `CREATE TABLE example_transform_records (
 app_id TEXT NOT NULL REFERENCES fons_meta(app_id),
 record_id TEXT NOT NULL CHECK(length(record_id) BETWEEN 1 AND 255),
 text TEXT NOT NULL,
 revision INTEGER NOT NULL CHECK(typeof(revision)='integer' AND revision>0),
 last_operation_id TEXT NOT NULL,
 PRIMARY KEY(app_id,record_id)
);`}}
}
