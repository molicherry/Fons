package main

import (
	"debug/buildinfo"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"fons.dev/fons/tools/internal/format"
	"fons.dev/fons/tools/internal/starter"
)

type kit struct {
	share  string
	goPath string
	env    []string
}

func openKit() (kit, error) {
	var k kit
	exe, err := os.Executable()
	if err != nil {
		return k, err
	}
	k.share = filepath.Join(filepath.Dir(filepath.Dir(exe)), "share")
	k.goPath, err = exec.LookPath("go")
	if err != nil {
		return k, errors.New("install " + format.Go + " and add it to PATH")
	}
	cache, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(cache) {
		return k, errors.New("need a private user cache directory")
	}
	path := filepath.ToSlash(filepath.Join(k.share, "proxy"))
	if runtime.GOOS == "windows" {
		path = "/" + path
	}
	proxy := (&url.URL{Scheme: "file", Path: path}).String()
	// Keep the user's PATH, home and private temp directory. Discard any
	// inherited Go workspace, toolchain, flags, experiments and cgo settings.
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(strings.ToUpper(kv), "=")
		if !strings.HasPrefix(key, "GO") && !strings.HasPrefix(key, "CGO_") && !strings.HasPrefix(key, "FONS_") {
			k.env = append(k.env, kv)
		}
	}
	k.env = append(k.env, "GOENV=off", "GOTOOLCHAIN=local", "GOWORK=off", "GOPROXY="+proxy,
		"GONOPROXY=none", "GOSUMDB=off", "GOVCS=*:off", "CGO_ENABLED=0", "GOAMD64=v1",
		"GOMODCACHE="+filepath.Join(cache, "fons", "modules-"+format.Candidate))
	// A separate build cache is safe to share with the user's other projects.
	if v := os.Getenv("GOCACHE"); filepath.IsAbs(v) {
		k.env = append(k.env, "GOCACHE="+v)
	}
	if v := os.Getenv("GOMAXPROCS"); v != "" {
		k.env = append(k.env, "GOMAXPROCS="+v)
	}
	b, err := k.goCmd(runtime.GOOS, runtime.GOARCH, "env", "GOVERSION").Output()
	if err != nil || strings.TrimSpace(string(b)) != format.Go {
		return k, errors.New("this kit requires " + format.Go)
	}
	return k, nil
}

func (k kit) goCmd(platform, arch string, args ...string) *exec.Cmd {
	cmd := exec.Command(k.goPath, args...)
	cmd.Env = append(k.env, "GOOS="+platform, "GOARCH="+arch)
	cmd.Stderr = os.Stderr
	return cmd
}

func (k kit) assets(p format.Project) (format.Payload, error) {
	files := format.Payload{}
	for name, pin := range p.Assets() {
		b, err := format.Read(filepath.Join(k.share, name), 2<<20)
		if err != nil || format.Hash(b) != pin {
			return nil, fmt.Errorf("missing or changed kit asset %s", name)
		}
		files[name] = b
	}
	return files, nil
}

func flags(p format.Project, verb string) []string {
	args := []string{verb, "-mod=readonly", "-trimpath", "-buildvcs=false"}
	if p.Template == "web" {
		args = append(args, "-tags=fons_web")
	}
	return args
}

func (k kit) doctor(p format.Project) error {
	if _, err := k.assets(p); err != nil {
		return err
	}
	if err := starter.VerifyKit(k.share); err != nil {
		return err
	}
	if p.ID == "" {
		return nil
	}
	if p.Template == "web" {
		if _, err := starter.CheckUI(); err != nil {
			return err
		}
	}
	args := append(flags(p, "list"), "-deps", "-test", "./...")
	if err := k.goCmd(runtime.GOOS, runtime.GOARCH, args...).Run(); err != nil {
		return err
	}
	return k.goCmd(runtime.GOOS, runtime.GOARCH, "mod", "verify").Run()
}

// Check the actual link, including the exact reviewed SDK checksum and
// absence of the optional database and processor engines in every starter.
func inspect(path string, p format.Project, target string) error {
	info, err := buildinfo.ReadFile(path)
	if err != nil || info.GoVersion != format.Go || info.Main.Path != p.Module || info.Path != p.Module || info.Main.Replace != nil {
		return errors.New("unexpected Go program identity")
	}
	settings := map[string]string{}
	for _, v := range info.Settings {
		settings[v.Key] = v.Value
	}
	if settings["GOOS"] != target || settings["GOARCH"] != "amd64" || settings["CGO_ENABLED"] != "0" || settings["GOAMD64"] != "v1" ||
		(settings["-tags"] == "fons_web") != (p.Template == "web") {
		return errors.New("unexpected build settings")
	}
	found := false
	for _, dep := range info.Deps {
		if dep.Replace != nil || strings.HasPrefix(dep.Path, "github.com/jackc/") || strings.HasPrefix(dep.Path, "github.com/redis/") || dep.Path == "github.com/tetratelabs/wazero" {
			return fmt.Errorf("dependency outside starter profile: %s", dep.Path)
		}
		if dep.Path == format.Module {
			found = dep.Version == format.Version && dep.Sum == format.Sum
		}
	}
	if !found {
		return errors.New("application must link the pinned public SDK")
	}
	return nil
}

func (k kit) compile(p format.Project, target string) (format.Manifest, format.Payload, error) {
	mod, sum := starter.Locks(p)
	m := format.Manifest{Schema: "fons.package/v1", Tools: format.Candidate, Project: p, Platform: target, Arch: "amd64", Compiler: format.Go, Mod: format.Hash(mod)}
	if p.Template == "plugin" {
		m.Platform = "wasip1"
		m.Arch = "wasm"
	} else {
		m.Sum = format.Hash(sum)
	}
	files, err := k.assets(p)
	if err != nil {
		return m, nil, err
	}
	tmp, err := os.MkdirTemp("", "fons-build-")
	if err != nil {
		return m, nil, err
	}
	defer os.RemoveAll(tmp)
	path := filepath.Join(tmp, filepath.Base(m.Program()))
	link := "-ldflags=-s -w"
	if p.Template == "web" {
		if err = starter.Editor(tmp, k.env, files); err != nil {
			return m, nil, err
		}
		link += " -X main.editorPin=" + format.Hash(files["web/editor/integrity.json"])
	}
	args := append(flags(p, "build"), link, "-o", path, ".")
	if err = k.goCmd(m.Platform, m.Arch, args...).Run(); err != nil {
		return m, nil, err
	}
	program, err := format.Read(path, format.MaxProgram)
	if err != nil {
		return m, nil, err
	}
	if p.Template == "plugin" {
		plugin, err := starter.Processor(p, program)
		if err != nil {
			return m, nil, err
		}
		for path, b := range plugin {
			files[path] = b
		}
	} else {
		if err = inspect(path, p, target); err != nil {
			return m, nil, err
		}
		files[m.Program()] = program
	}
	again, err := starter.Load()
	if err != nil || again != p {
		return m, nil, errors.New("project changed during build")
	}
	if err = m.Seal(files); err != nil {
		return m, nil, err
	}
	return m, files, nil
}

func (k kit) dev(p format.Project, check bool) error {
	var cmd *exec.Cmd
	if p.Template == "plugin" {
		if check {
			return errors.New("use fons test for a processor")
		}
		cmd = k.goCmd(runtime.GOOS, runtime.GOARCH, append(flags(p, "run"), ".")...)
	} else {
		m, files, err := k.compile(p, runtime.GOOS)
		if err != nil {
			return err
		}
		dir, err := os.MkdirTemp("", "fons-dev-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		code := filepath.Join(dir, "code")
		if err = m.Expand(code, files); err != nil {
			return err
		}
		args := []string{"--db", filepath.Join(dir, "dev.db"), "--create"}
		if check {
			args = append(args, "--check")
		}
		cmd = exec.Command(filepath.Join(code, m.Program()), args...)
		cmd.Dir = dir
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}
