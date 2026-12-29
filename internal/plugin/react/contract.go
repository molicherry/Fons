//go:build fons_web && (linux || windows)

// Package react validates trusted Web artifacts and assembles authorized
// contribution manifests. UI metadata never supplies an execution identity.
package react

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/plugin/artifact"
)

type Versions struct {
	React string `json:"react"`
	DOM   string `json:"react_dom"`
	SDK   string `json:"web_sdk"`
}

var versions = Versions{"19.3.1", "19.3.1", "1.0.0"}
var shared = map[string]string{"react": "react.js", "react/jsx-runtime": "jsx.js", "react/jsx-dev-runtime": "jsxdev.js", "react-dom": "dom.js", "react-dom/client": "client.js", "@fons/web": "sdk.js"}

type Contract struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}
type Range struct {
	Min string `json:"min"`
	Max string `json:"max_exclusive"`
}
type requirements struct {
	Host  Range `json:"host_api"`
	SDK   Range `json:"web_sdk"`
	React Range `json:"react"`
}
type definition struct {
	Schema    string              `json:"schema"`
	Styles    []string            `json:"styles"`
	Shared    Versions            `json:"shared_runtime"`
	APIs      map[string][]string `json:"api_contracts"`
	Component string              `json:"component"`
	Props     json.RawMessage     `json:"props_schema"`
}
type contribution struct {
	ID       string     `json:"id"`
	Kind     string     `json:"kind"`
	Contract Contract   `json:"contract"`
	Entry    string     `json:"entry"`
	UI       definition `json:"ui"`
}
type declaration struct {
	Schema        string         `json:"schema"`
	ID            string         `json:"id"`
	Version       string         `json:"version"`
	Kinds         []string       `json:"kinds"`
	Requires      requirements   `json:"requires"`
	Contributions []contribution `json:"contributions"`
}
type Runtime struct {
	Versions Versions          `json:"versions"`
	Imports  map[string]string `json:"imports"`
}
type Contribution struct {
	ID        string          `json:"id"`
	Contract  Contract        `json:"contract"`
	Binding   string          `json:"binding_id"`
	Revision  int64           `json:"binding_revision,string"`
	Component string          `json:"component"`
	Props     json.RawMessage `json:"props_schema"`
	Entry     string          `json:"entry_url"`
	Styles    []string        `json:"style_urls"`
}
type Plugin struct {
	ID            string         `json:"plugin_id"`
	Release       string         `json:"release"`
	Generation    string         `json:"generation"`
	Contributions []Contribution `json:"contributions"`
}
type Manifest struct {
	Schema   string            `json:"schema"`
	App      string            `json:"application_id"`
	Revision string            `json:"manifest_revision"`
	APIs     map[string]string `json:"api_contracts"`
	Shared   Runtime           `json:"shared_runtime"`
	Plugins  []Plugin          `json:"plugins"`
}

// The first application accepts a fixed, reviewed Draft 2020-12 object
// schema. Exact structural equality rejects extra keywords, remote and
// recursive references and unreviewed constraints at this boundary.
const RecordProps = `{"type":"object","properties":{"recordId":{"type":"string","pattern":"^[a-z][a-z0-9-]{0,39}$"}},"required":["recordId"],"additionalProperties":false}`

type Slot struct {
	Version string
	APIs    []string
}
type Profile struct {
	Slots map[string]Slot
	APIs  map[string]string
}

var identifier = regexp.MustCompile(`^[a-z][a-z0-9]*(?:[.-][a-z0-9]+)*$`)
var component = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,127}$`)
var version = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func validID(s string) bool { return len(s) <= 128 && identifier.MatchString(s) }
func semver(s string) bool  { return len(s) <= 64 && version.MatchString(s) }
func compare(a, b string) int {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for j := range x {
		if len(x[j]) != len(y[j]) {
			return len(x[j]) - len(y[j])
		}
		if diff := strings.Compare(x[j], y[j]); diff != 0 {
			return diff
		}
	}
	return 0
}
func (r Range) contains(v string) bool {
	return semver(r.Min) && semver(r.Max) && compare(v, r.Min) >= 0 && compare(v, r.Max) < 0
}
func bad(reason string) error         { return fault.New("INVALID_ARGUMENT", "web."+reason) }
func unsupported(reason string) error { return fault.New("UNSUPPORTED_VERSION", "web."+reason) }
func checkPlugin(flat *artifact.Flat, id string, p Profile) (declaration, error) {
	var m declaration
	if jsonwire.StrictDecode(flat.Bytes("plugin.json"), &m) != nil || m.Schema != "fons.plugin/v1" || !validID(id) || m.ID != id || !semver(m.Version) || !slices.Equal(m.Kinds, []string{"react"}) || len(m.Contributions) == 0 || len(m.Contributions) > len(p.Slots) {
		return m, bad("manifest")
	}
	if !m.Requires.Host.contains("1.0.0") || !m.Requires.SDK.contains(versions.SDK) || !m.Requires.React.contains(versions.React) {
		return m, unsupported("requirements")
	}
	names, slots := map[string]bool{}, map[string]bool{}
	allowed := map[string]bool{"plugin.json": true, "graph.json": true, "integrity.json": true, "entry.js": true}
	expected, _ := jsonwire.Canonical([]byte(RecordProps))
	for _, c := range m.Contributions {
		ui := c.UI
		if !validID(c.ID) || names[c.ID] || c.Kind != "react" || c.Entry != "entry.js" || !component.MatchString(ui.Component) || ui.Schema != "fons.web-contributions/v1" || ui.Styles == nil || len(ui.Styles) > 8 || ui.APIs == nil {
			return m, bad("contribution")
		}
		if ui.Shared != versions {
			return m, unsupported("shared-runtime")
		}
		slot, ok := p.Slots[c.Contract.ID]
		if !ok || slots[c.Contract.ID] || slot.Version != c.Contract.Version {
			return m, unsupported("slot")
		}
		if len(slot.APIs) != len(ui.APIs) {
			return m, unsupported("api-contracts")
		}
		for _, k := range slot.APIs {
			if p.APIs[k] == "" || !slices.Equal(ui.APIs[k], []string{p.APIs[k]}) {
				return m, unsupported("api-contracts")
			}
		}
		props, e := jsonwire.Canonical(ui.Props)
		if e != nil || !bytes.Equal(props, expected) {
			return m, unsupported("props-schema")
		}
		styles := map[string]bool{}
		for _, name := range ui.Styles {
			data := flat.Bytes(name)
			if styles[name] || !strings.HasSuffix(name, ".css") || data == nil || bytes.Contains(bytes.ToLower(data), []byte("@import")) || bytes.Contains(bytes.ToLower(data), []byte("url(")) {
				return m, bad("style")
			}
			allowed[name] = true
			styles[name] = true
		}
		names[c.ID] = true
		slots[c.Contract.ID] = true
	}
	for _, name := range flat.Names() {
		if !allowed[name] {
			return m, bad("unexpected-file")
		}
	}
	if flat.Bytes("entry.js") == nil {
		return m, bad("entry")
	}
	return m, checkGraph(flat, true)
}
