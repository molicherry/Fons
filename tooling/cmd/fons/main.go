// Command fons is the offline developer CLI. Install it separately from cmd/fons.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"fons.dev/fons/tools/internal/format"
	"fons.dev/fons/tools/internal/starter"
)

const help = `Fons private developer kit ` + format.Candidate + `
  fons new [--template minimal|headless|web|plugin] [--module example.org/name] name
  fons doctor                  check kit or current project
  fons dev [--check]           start a disposable local instance on stdin/stdout
  fons test                    run project tests, uncached
  fons build [--out DIR]       produce a new directory with validated files
  fons package [--out FILE]    rebuild a deterministic private archive
Build and package accept --target linux|windows for amd64 applications.
Use a new output path. A plugin always targets wasip1/wasm.`

func printJSON(v any) error { return json.NewEncoder(os.Stdout).Encode(v) }

func newProject(args []string) error {
	f := flag.NewFlagSet("new", flag.ContinueOnError)
	kind := f.String("template", "minimal", "minimal, headless, web or plugin")
	module := f.String("module", "", "independent Go module path")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 1 {
		return errors.New("expected one new project name")
	}
	id := f.Arg(0)
	if *module == "" {
		*module = "example.org/" + id
	}
	p := format.Project{Schema: format.ProjectSchema, ID: id, Module: *module, Template: *kind, Revision: 1, SDK: format.SDK}
	if p.Template == "plugin" {
		p.SDK = "processor/v1"
	}
	if err := starter.Generate(p); err != nil {
		return err
	}
	return printJSON(p)
}

func output(k kit, p format.Project, verb string, args []string) error {
	f := flag.NewFlagSet(verb, flag.ContinueOnError)
	out := f.String("out", "", "new output path")
	platform := f.String("target", runtime.GOOS, "linux or windows")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || *platform != "linux" && *platform != "windows" {
		return errors.New("expected linux or windows")
	}
	if p.Template == "plugin" {
		var override bool
		f.Visit(func(v *flag.Flag) { override = override || v.Name == "target" })
		if override {
			return errors.New("processor target is fixed")
		}
	}
	m, files, err := k.compile(p, *platform)
	if err != nil {
		return err
	}
	if *out == "" {
		if err = os.Mkdir("dist", 0700); err != nil && !os.IsExist(err) {
			return err
		}
		st, err := os.Lstat("dist")
		if err != nil || !st.IsDir() {
			return errors.New("dist must be a directory")
		}
		*out = filepath.Join("dist", fmt.Sprintf("%s-r%d-%s-%s", p.ID, p.Revision, m.Platform, m.Arch))
		if verb == "package" {
			*out += ".zip"
		}
	}
	dir, err := os.MkdirTemp(filepath.Dir(*out), ".output-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	temp := filepath.Join(dir, "product")
	result := map[string]any{"out": *out, "manifest_sha256": format.Hash(m.Bytes()), "program_sha256": m.Entry(m.Program()).SHA}
	if p.Template == "plugin" {
		result["release"] = "sha256:" + m.Entry("plugin/integrity.json").SHA
	}
	if verb == "package" {
		data, err := m.Encode(files)
		if err != nil {
			return err
		}
		if err = format.Write(temp, data, 0600); err != nil {
			return err
		}
		result["sha256"] = format.Hash(data)
		result["bytes"] = len(data)
	} else if err = m.Expand(temp, files); err != nil {
		return err
	}
	if err = format.Publish(temp, *out); err != nil {
		return fmt.Errorf("need a fresh output path: %w", err)
	}
	return printJSON(result)
}

func run(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		fmt.Println(help)
		return nil
	}
	if err := format.CheckPlatform(); err != nil {
		return err
	}
	verb, args := args[0], args[1:]
	if verb == "new" {
		return newProject(args)
	}
	k, err := openKit()
	if err != nil {
		return err
	}
	p, err := starter.Load()
	if err != nil {
		if _, missing := os.Lstat("fons.json"); verb != "doctor" || !os.IsNotExist(missing) {
			return err
		}
		p = format.Project{Template: "web", SDK: format.SDK}
	}
	switch verb {
	case "doctor":
		if len(args) != 0 {
			return errors.New("unexpected arguments")
		}
		if err = k.doctor(p); err != nil {
			return err
		}
		return printJSON(map[string]any{"ok": true, "project": p.ID, "go": format.Go, "tools": format.Candidate, "sdk": p.SDK, "offline": true})
	case "test":
		if len(args) != 0 {
			return errors.New("unexpected arguments")
		}
		cmd := k.goCmd(runtime.GOOS, runtime.GOARCH, append(flags(p, "test"), "-count=1", "./...")...)
		cmd.Stdout = os.Stdout
		return cmd.Run()
	case "dev":
		if len(args) > 1 || len(args) == 1 && args[0] != "--check" {
			return errors.New("expected dev [--check]")
		}
		return k.dev(p, len(args) == 1)
	case "build", "package":
		return output(k, p, verb, args)
	default:
		return errors.New(help)
	}
}
func main() {
	if err := run(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "fons:", err)
		os.Exit(1)
	}
}
