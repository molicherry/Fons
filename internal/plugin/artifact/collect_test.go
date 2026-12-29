//go:build fons_web && (linux || windows)

package artifact

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type stopAtFile struct {
	context.Context
	root string
}

func (s stopAtFile) Err() error {
	list, err := os.ReadDir(s.root)
	if err == nil && len(list) == 1 && stageName.MatchString(list[0].Name()) {
		children, e := os.ReadDir(filepath.Join(s.root, list[0].Name()))
		if e == nil && len(children) == 1 {
			os.Exit(80)
		}
	}
	return s.Context.Err()
}

func TestFlatInterruptedStage(t *testing.T) {
	pin := "sha256:" + strings.Repeat("a", 64)
	if root := os.Getenv("FONS_TEST_STAGE"); root != "" {
		// Only the incomplete stage is observable. Validation of the complete
		// candidate and publication must not have happened yet.
		b := &Flat{release: pin, files: map[string][]byte{"entry.js": []byte("export{}"), "integrity.json": []byte("{}")}}
		t.Fatal("missed shutdown", b.Publish(stopAtFile{t.Context(), root}, root))
	}
	ctx := t.Context()
	root := filepath.Join(t.TempDir(), "assets")
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestFlatInterruptedStage$")
	cmd.Env = append(os.Environ(), "FONS_TEST_STAGE="+root)
	log, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 80 {
		t.Fatalf("stage: %v %s", err, log)
	}
	if _, err = os.Stat(filepath.Join(root, pin[7:])); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("partial release published")
	}
	keep := map[string]bool{pin: true}
	before, e := CollectFlat(ctx, root, keep, time.Now().Add(-time.Hour))
	if e != nil || before.Deferred != 1 || before.Removed != 0 {
		t.Fatal(before, e)
	}
	// Unknown names and nested trees cannot enter the flat deletion path.
	other := filepath.Join(root, strings.Repeat("b", 64))
	if e = createPrivateDir(other); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(filepath.Join(other, "x.js"), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(root, "unrelated"), []byte("safe"), 0600); e != nil {
		t.Fatal(e)
	}
	after, e := CollectFlat(ctx, root, keep, time.Now().Add(time.Hour))
	if e != nil || after.Removed != 1 || after.Deferred != 2 {
		t.Fatal(after, e)
	}
	if _, err = os.Stat(filepath.Join(other, "x.js")); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(root, "unrelated")); err != nil {
		t.Fatal(err)
	}
}
