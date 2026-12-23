//go:build fons_wasm

// Package artifact accepts only the bounded, single-contribution processor
// profile of fons.plugin/v1. Every supported filename is a Host constant.
package artifact

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strconv"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/plugin/wasm"
)

type Profile struct {
	Builtin                  string
	Extension, Query         wasm.Contract
	Plan                     string
	TextSchema, ConfigSchema []byte
}

const (
	manifestName  = "plugin.json"
	integrityName = "integrity.json"
	entry         = "processor.wasm"
	inputSchema   = "contracts/input.schema.json"
	outputSchema  = "contracts/output.schema.json"
	configSchema  = "contracts/config.schema.json"
	maxMetadata   = 64 << 10
)

type manifest struct {
	Schema   string   `json:"schema"`
	ID       string   `json:"id"`
	Version  string   `json:"version"`
	Kinds    []string `json:"kinds"`
	Requires struct {
		Host struct {
			Min string `json:"min"`
			Max string `json:"max_exclusive"`
		} `json:"host_api"`
		ABI string `json:"processor_abi"`
	} `json:"requires"`
	Contributions []struct {
		ID       string        `json:"id"`
		Kind     string        `json:"kind"`
		Contract wasm.Contract `json:"contract"`
		Entry    string        `json:"entry"`
		Input    string        `json:"input_schema"`
		Output   string        `json:"output_schema"`
		Plan     string        `json:"plan_contract"`
	} `json:"contributions"`
	Queries []wasm.Contract `json:"queries"`
	Config  string          `json:"config_schema"`
}

type integrity struct {
	Schema string `json:"schema"`
	Files  map[string]struct {
		Size string `json:"size"`
		Hash string `json:"sha256"`
	} `json:"files"`
}

type Bundle struct {
	ID, Release, Version, ContributionID string
	Manifest, Integrity                  []byte
	Module                               []byte
	Queries, Configurable, MayPlan       bool
	files                                map[string][]byte
}

var (
	idPattern      = regexp.MustCompile(`^[a-z][a-z0-9]*([.-][a-z0-9]+)*$`)
	semver         = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	releasePattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

func ValidID(s string) bool      { return len(s) <= 128 && idPattern.MatchString(s) }
func ValidRelease(s string) bool { return releasePattern.MatchString(s) }
func digest(b []byte) string     { v := sha256.Sum256(b); return hex.EncodeToString(v[:]) }
func badIntegrity() error        { return fault.New("INVALID_ARGUMENT", "plugin.integrity-failed") }
func badManifest() error         { return fault.New("INVALID_ARGUMENT", "plugin.manifest-invalid") }

func sameSchema(a, b []byte) bool {
	x, e := jsonwire.Canonical(a)
	y, f := jsonwire.Canonical(b)
	return e == nil && f == nil && bytes.Equal(x, y)
}
func validVersion(v string) bool { return len(v) <= 64 && semver.MatchString(v) }

// Compare to the fixed Host API 1.0.0 without overflowing a machine integer.
func supportsHost(min, max string) bool {
	if !validVersion(min) || !validVersion(max) {
		return false
	}
	return (min[0] == '0' || min == "1.0.0") && max[0] != '0' && max != "1.0.0"
}

func validate(profile Profile, id, release string, files map[string][]byte) (*Bundle, error) {
	raw := files[integrityName]
	if !ValidRelease(release) || "sha256:"+digest(raw) != release {
		return nil, badIntegrity()
	}
	var list integrity
	if jsonwire.StrictDecode(raw, &list) != nil || list.Schema != "fons.integrity/v1" || len(list.Files)+1 != len(files) {
		return nil, badIntegrity()
	}
	for path, info := range list.Files {
		data, ok := files[path]
		if !ok || path == integrityName || len(data) == 0 || strconv.Itoa(len(data)) != info.Size || digest(data) != info.Hash {
			return nil, badIntegrity()
		}
	}
	var m manifest
	if jsonwire.StrictDecode(files[manifestName], &m) != nil || m.Schema != "fons.plugin/v1" || !ValidID(m.ID) || m.ID != id ||
		m.ID == profile.Builtin || !validVersion(m.Version) || len(m.Kinds) != 1 || m.Kinds[0] != "processor-wasm" ||
		len(m.Contributions) != 1 || len(m.Queries) > 1 {
		return nil, badManifest()
	}
	c := m.Contributions[0]
	if !ValidID(c.ID) || c.Kind != m.Kinds[0] || c.Entry != entry || c.Input != inputSchema || c.Output != outputSchema ||
		!bytes.HasPrefix(files[entry], []byte("\x00asm\x01\x00\x00\x00")) {
		return nil, badManifest()
	}
	// Empty optional identifiers must not silently turn into omitted fields.
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(files[manifestName], &fields)
	var contributions []map[string]json.RawMessage
	_ = json.Unmarshal(fields["contributions"], &contributions)
	if fields["config_schema"] != nil && m.Config == "" || contributions[0]["plan_contract"] != nil && c.Plan == "" {
		return nil, badManifest()
	}
	_, hasConfig := files[configSchema]
	if !supportsHost(m.Requires.Host.Min, m.Requires.Host.Max) || m.Requires.ABI != wasm.ABI || c.Contract != profile.Extension ||
		(c.Plan != "" && c.Plan != profile.Plan) || len(m.Queries) == 1 && m.Queries[0] != profile.Query ||
		!sameSchema(files[inputSchema], profile.TextSchema) || !sameSchema(files[outputSchema], profile.TextSchema) ||
		hasConfig != (m.Config != "") || hasConfig && (m.Config != configSchema || !sameSchema(files[configSchema], profile.ConfigSchema)) {
		return nil, fault.New("UNSUPPORTED_VERSION", "plugin.incompatible")
	}
	return &Bundle{ID: id, Release: release, Version: m.Version, ContributionID: c.ID, Manifest: files[manifestName], Integrity: raw, Module: files[entry],
		Queries: len(m.Queries) > 0, Configurable: hasConfig, MayPlan: c.Plan != "", files: files}, nil
}
