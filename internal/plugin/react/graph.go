//go:build fons_web && (linux || windows)

package react

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/js"

	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/plugin/artifact"
)

type graph struct {
	Schema string `json:"schema"`
	Build  string `json:"esbuild"`
	Inputs map[string]struct {
		Bytes   int `json:"bytes"`
		Imports []struct {
			Path     string `json:"path"`
			Kind     string `json:"kind"`
			External bool   `json:"external"`
		} `json:"imports"`
	} `json:"inputs"`
	Chunks map[string]struct {
		Bytes   int      `json:"bytes"`
		Inputs  []string `json:"inputs"`
		Imports []string `json:"imports"`
		Exports []string `json:"exports"`
	} `json:"chunks"`
}

var sourceFile = regexp.MustCompile(`^[A-Za-z0-9_-]+\.tsx?$`)

type imports struct {
	names   map[string]bool
	invalid bool
}

func (v *imports) Enter(node js.INode) js.IVisitor {
	var module []byte
	switch n := node.(type) {
	case *js.ImportStmt:
		module = n.Module
	case *js.ExportStmt:
		module = n.Module
	case *js.LiteralExpr:
		if n.TokenType == js.ImportToken {
			v.invalid = true
		}
	}
	if len(module) > 0 {
		specifier, e := strconv.Unquote(string(module))
		if e != nil || shared[specifier] == "" {
			v.invalid = true
		}
		v.names[specifier] = true
	}
	return v
}
func (*imports) Exit(js.INode) {}

func checkGraph(b *artifact.Flat, plugin bool) error {
	var g graph
	if jsonwire.StrictDecode(b.Bytes("graph.json"), &g) != nil || g.Schema != "fons.web-build/v1" || g.Build != "0.28.2" || len(g.Inputs) == 0 || len(g.Inputs) > 128 || len(g.Chunks) == 0 {
		return bad("build-graph")
	}
	external := map[string]bool{}
	for name, input := range g.Inputs {
		if input.Bytes < 1 || input.Imports == nil || plugin && !sourceFile.MatchString(name) {
			return bad("source")
		}
		for _, edge := range input.Imports {
			if plugin && edge.Kind != "import-statement" {
				return bad("import-kind")
			}
			if edge.External {
				if !plugin || shared[edge.Path] == "" {
					return bad("external")
				}
				external[edge.Path] = true
			} else if _, ok := g.Inputs[edge.Path]; !ok {
				return bad("input-edge")
			}
		}
	}
	if plugin && (g.Inputs["index.tsx"].Bytes == 0 || len(g.Chunks) != 1) {
		return bad("private-runtime")
	}
	for _, name := range b.Names() {
		if strings.HasSuffix(name, ".js") && g.Chunks[name].Bytes == 0 {
			return bad("untracked-chunk")
		}
	}
	for name, chunk := range g.Chunks {
		if !strings.HasSuffix(name, ".js") || len(b.Bytes(name)) != chunk.Bytes || chunk.Bytes <= 0 || chunk.Inputs == nil || chunk.Imports == nil || chunk.Exports == nil {
			return bad("chunk")
		}
		for _, source := range chunk.Inputs {
			if _, ok := g.Inputs[source]; !ok {
				return bad("chunk-input")
			}
		}
		if plugin {
			if name != "entry.js" || !slices.Contains(chunk.Exports, "activate") || !slices.Contains(chunk.Inputs, "index.tsx") || chunk.Bytes > 256<<10 {
				return bad("entry-exports")
			}
			ast, err := js.Parse(parse.NewInputBytes(b.Bytes(name)), js.Options{})
			if err != nil {
				return bad("entry-syntax")
			}
			visited := &imports{names: map[string]bool{}}
			js.Walk(visited, ast)
			if visited.invalid || !slices.Equal(slices.Sorted(maps.Keys(visited.names)), chunk.Imports) {
				return bad("entry-imports")
			}
			for _, specifier := range chunk.Imports {
				if !external[specifier] {
					return bad("missing-external")
				}
			}
		} else {
			for _, specifier := range chunk.Imports {
				if !strings.HasPrefix(specifier, "./") || g.Chunks[specifier[2:]].Bytes == 0 {
					return bad("runtime-chunk")
				}
			}
		}
	}
	return nil
}
func checkRuntime(b *artifact.Flat) error {
	var runtime struct {
		Schema   string            `json:"schema"`
		Versions Versions          `json:"versions"`
		Imports  map[string]string `json:"imports"`
	}
	if jsonwire.StrictDecode(b.Bytes("runtime.json"), &runtime) != nil || runtime.Schema != "fons.runtime/v1" || runtime.Versions != versions || !maps.Equal(runtime.Imports, shared) {
		return unsupported("runtime")
	}
	for _, file := range shared {
		if b.Bytes(file) == nil {
			return bad("shared-entry")
		}
	}
	if b.Bytes("shell.js") == nil || b.Bytes("theme.css") == nil {
		return bad("shell")
	}
	return checkGraph(b, false)
}
