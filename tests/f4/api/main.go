// Command api checks the exported Go preview using the active platform's
// compiler. It adds no imports to the SDK, Host or default binary.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"go/importer"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
)

const (
	contracts = "fons.dev/fons/sdk/go"
	assembly  = "fons.dev/fons/sdk/host"
	baseline  = "tests/f4/go-preview.json"
)

func exports(pkg *types.Package) []string {
	out := []string{"package " + pkg.Name()}
	// Include public struct fields in declaration order, tags and embedding.
	// Host internals are opaque. Comparability still affects external code.
	for _, name := range pkg.Scope().Names() {
		obj := pkg.Scope().Lookup(name)
		if !obj.Exported() {
			continue
		}
		s := types.ObjectString(obj, nil)
		switch v := obj.(type) {
		case *types.Const:
			s += " = " + v.Val().ExactString()
		case *types.TypeName:
			n, ok := v.Type().(*types.Named)
			if !ok || v.IsAlias() {
				break
			}
			if t, ok := n.Underlying().(*types.Struct); ok && n.TypeParams().Len() == 0 {
				opaque := false
				s = "type " + name + " struct comparable=" + strconv.FormatBool(types.Comparable(t))
				for i := 0; i < t.NumFields(); i++ {
					f := t.Field(i)
					if !f.Exported() {
						opaque = true
						continue
					}
					line := "field " + name + "." + f.Name() + " " + types.TypeString(f.Type(), nil)
					if f.Embedded() {
						line += " embedded"
					}
					if t.Tag(i) != "" {
						line += " " + strconv.Quote(t.Tag(i))
					}
					out = append(out, line)
				}
				if opaque {
					s += " opaque"
				}
			}
			// *T includes both pointer and value receivers. Preserve the
			// receiver on each public method, including promoted methods.
			methods := types.NewMethodSet(types.NewPointer(n))
			for i := 0; i < methods.Len(); i++ {
				sel := methods.At(i)
				if method := sel.Obj(); method.Exported() {
					out = append(out, "method "+name+" "+types.ObjectString(method, nil))
				}
			}
		}
		out = append(out, s)
	}
	return out
}

func inspect(dir, tags string) (map[string][]string, error) {
	args := []string{"list", "-deps", "-mod=readonly", "-export", "-json=ImportPath,Export", "-tags=" + tags, contracts, assembly}
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOENV=off", "GOFLAGS=", "GOTOOLCHAIN=local", "GOPROXY=off")
	cmd.Stderr = os.Stderr
	data, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	archives := map[string]string{}
	dec := json.NewDecoder(bytes.NewReader(data))
	for dec.More() {
		var item struct{ ImportPath, Export string }
		if err = dec.Decode(&item); err != nil {
			return nil, err
		}
		archives[item.ImportPath] = item.Export
	}
	imp := importer.ForCompiler(token.NewFileSet(), "gc", func(path string) (io.ReadCloser, error) {
		return os.Open(archives[path])
	})
	out := map[string][]string{}
	for _, path := range []string{contracts, assembly} {
		pkg, err := imp.Import(path)
		if err != nil {
			return nil, err
		}
		out[path] = exports(pkg)
	}
	return out, nil
}

// Store the common API once. Enabling Web can only add assembly symbols.
func snapshot(dir string) ([]byte, error) {
	head, err := inspect(dir, "")
	if err != nil {
		return nil, err
	}
	web, err := inspect(dir, "fons_web")
	if err != nil {
		return nil, err
	}
	if !slices.Equal(head[contracts], web[contracts]) {
		return nil, fmt.Errorf("Web changed public contracts")
	}
	added := []string{}
	common := head[assembly]
	for _, line := range web[assembly] {
		if len(common) > 0 && common[0] == line {
			common = common[1:]
		} else {
			added = append(added, line)
		}
	}
	if len(common) != 0 {
		return nil, fmt.Errorf("Web changed existing Host API")
	}
	head[assembly+" (fons_web)"] = added
	data, err := json.MarshalIndent(head, "", "  ")
	return append(data, '\n'), err
}

func check() error {
	dir := flag.String("dir", ".", "directory of an alternate trusted checkout to examine")
	display := flag.Bool("print", false, "print current API for review without updating the lock")
	flag.Parse()
	if flag.NArg() != 0 {
		return fmt.Errorf("unexpected command argument")
	}
	actual, err := snapshot(*dir)
	if err != nil {
		return err
	}
	if *display {
		_, err = os.Stdout.Write(actual)
		return err
	}
	want, err := os.ReadFile(baseline)
	if err != nil {
		return err
	}
	if !bytes.Equal(actual, want) {
		return fmt.Errorf("public Go API changed, review go run ./tests/f4/api -print against %s", baseline)
	}
	fmt.Printf("Go preview API %x\n", sha256.Sum256(want))
	return nil
}

func main() {
	if err := check(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
