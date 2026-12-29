package install

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"fons.dev/fons/tools/internal/format"
)

type output struct{ body bytes.Buffer }

func (b *output) Write(p []byte) (int, error) {
	if len(p) > 4096-b.body.Len() {
		return 0, errors.New("oversized startup response")
	}
	return b.body.Write(p)
}

func (m *manager) launch(v slot, probe bool, upgrade string, create bool, application ...string) error {
	path := filepath.Join(codeDir(m.root, v.ID), v.Release.Project.File(m.state.Platform))
	args := []string{"--db", filepath.Join(dataDir(m.root, v.ID), database), "--config", filepath.Join(m.root, configFile)}
	if create {
		args = append(args, "--create")
	}
	if upgrade != "" {
		args = append(args, "--upgrade-from", "sha256:"+upgrade)
	}
	if v.Web != 0 {
		args = append(args, "--web-revision", strconv.FormatInt(v.Web, 10))
	}
	if probe {
		args = append(args, "--check")
	} else if len(application) > 0 {
		// Do not let an application subcommand change the deployment flags.
		args = append(args, "--")
		args = append(args, application...)
	}
	ctx := context.Background()
	if probe {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = slotDir(m.root, v.ID)
	if err := inherit(cmd, m.guard); err != nil {
		return err
	}
	if !probe {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		return cmd.Run()
	}
	// Probes need no credentials and never consume the operator's stdin.
	cmd.Env = []string{}
	for _, v := range os.Environ() {
		key, _, _ := strings.Cut(v, "=")
		switch strings.ToUpper(key) {
		case "SYSTEMROOT", "WINDIR", "TEMP", "TMP", "TMPDIR", "LOCALAPPDATA", "USERPROFILE", "HOME":
			cmd.Env = append(cmd.Env, v)
		}
	}
	var out output
	cmd.Stdout = &out
	cmd.WaitDelay = 3 * time.Second
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("application startup probe failed: %w", err)
	}
	var ready format.Ready
	p := v.Release.Project
	expected := format.Ready{ID: p.ID, Template: p.Template, Revision: p.Revision, SDK: p.SDK, Ready: true}
	if format.Canonical(bytes.TrimSpace(out.body.Bytes()), &ready, false) != nil || ready != expected {
		return errors.New("application probe identity mismatch")
	}
	return nil
}

func (m *manager) run(application []string) error {
	if !m.state.installed() {
		return errors.New("application is uninstalled")
	}
	v := *m.state.current()
	hold, err := storageLock(m.root, v.ID)
	if err != nil {
		return err
	}
	_, err = inspectData(dataDir(m.root, v.ID), "", false)
	if err = errors.Join(err, hold.Close()); err != nil {
		return err
	}
	if _, err := verifyCode(codeDir(m.root, v.ID), v.Release, false, false); err != nil {
		return err
	}
	return m.launch(v, false, "", false, application...)
}
