//go:build fons_wasm && (linux || windows)

package plugin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"testing"
	"time"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/plugin/artifact"
)

// The barrier wraps the repository in the test subprocess only. No production
// hook or polling of staging paths is needed to reach these cut points.
type crashRepository struct {
	control.ProcessorRepository
	point string
}

func (r crashRepository) at(step string) {
	if r.point == step {
		fmt.Println("reached", step)
		self, err := os.FindProcess(os.Getpid())
		if err != nil {
			panic(err)
		}
		_ = self.Kill()
		panic("process survived")
	}
}
func (r crashRepository) StagePlugin(ctx context.Context, c control.PluginChange) error {
	r.at("published")
	if err := r.ProcessorRepository.StagePlugin(ctx, c); err != nil {
		return err
	}
	r.at("staged")
	return nil
}
func (r crashRepository) ApplyPlugin(ctx context.Context, c control.PluginChange, next control.Registry) error {
	if err := r.ProcessorRepository.ApplyPlugin(ctx, c, next); err != nil {
		return err
	}
	r.at("registered")
	return nil
}

func processKilled(exit *exec.ExitError) bool {
	if runtime.GOOS == "windows" {
		return exit.ExitCode() == 1
	}
	return exit.Sys().(syscall.WaitStatus).Signal() == syscall.SIGKILL
}

func TestPluginPublicationCrash(t *testing.T) {
	if step := os.Getenv("FONS_TEST_PROCESSOR_CUT"); step != "" {
		f := openFixture(t, os.Getenv("FONS_TEST_PROCESSOR_DIR"), true)
		if err := f.manager.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
		f.start(crashRepository{f.repo, step})
		_, err := f.manager.Apply(t.Context(), json.RawMessage(os.Getenv("FONS_TEST_PROCESSOR_INSTALL")))
		t.Fatalf("did not reach %s: %v", step, err)
	}

	request := build(t, "trim")
	for _, step := range []string{"published", "staged", "registered"} {
		t.Run(step, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestPluginPublicationCrash$")
			cmd.Env = append(cmd.Environ(), "FONS_TEST_PROCESSOR_DIR="+dir, "FONS_TEST_PROCESSOR_CUT="+step,
				"FONS_TEST_PROCESSOR_INSTALL="+string(marshal(request)))
			output, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || !processKilled(exit) ||
				!bytes.Contains(output, []byte("reached "+step)) || ctx.Err() != nil {
				t.Fatalf("wrong crash point %v: %s", err, output)
			}
			f := openFixture(t, dir, false)
			id, pin := request["plugin_id"].(string), request["release"].(string)
			if _, err := artifact.Load(ctx, headless.ProcessorSpec().Profile, f.root, id, pin); err != nil {
				t.Fatalf("invalid durable publication: %v", err)
			}
			releases, err := f.repo.Releases(ctx)
			if err != nil {
				t.Fatal(err)
			}
			state, err := f.repo.Registry(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			op, err := f.repo.Operation(ctx, request["operation_id"].(string))
			if step == "registered" {
				p := state.Plugins[id]
				if err != nil || !op.Effective || len(releases) != 1 || p.Release != pin || p.Desired != "disabled" || len(p.Grants) != 0 {
					t.Fatalf("bad confirmed release: %+v %+v %v", op, p, err)
				}
			} else {
				if len(releases)+len(state.Plugins) != 0 {
					t.Fatal("unregistered bytes acquired a database reference")
				}
				if step == "published" && (err == nil || fault.Public(err).Code != "NOT_FOUND") ||
					step == "staged" && (err != nil || op.State != "failed" || op.Effective) {
					t.Fatalf("bad interrupted install: %+v %v", op, err)
				}
			}
			if len(state.Binding.Providers) != 1 || state.Binding.Providers[0] != headless.ProviderID {
				t.Fatal("restart implicitly activated the release")
			}
			f.assertFacts(0, 0)
			retry := object{}
			for k, v := range request {
				retry[k] = v
			}
			retry["operation_id"] = "explicit-retry"
			f.apply(retry, "")
			if releases, err = f.repo.Releases(ctx); err != nil || len(releases) != 1 {
				t.Fatalf("retry after %s: %+v %v", step, releases, err)
			}
		})
	}
}
