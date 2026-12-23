//go:build fons_wasm && (linux || windows)

package artifact

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"

	"fons.dev/fons/internal/fault"
)

func stageDirectory(parent string) (string, error) {
	stage := filepath.Join(parent, ".stage-"+rand.Text())
	return stage, createPrivateDir(stage)
}

// ExactInventory checks the closed set on a backup, including an empty
// registry. A live store may additionally have an unregistered crash remnant.
func ExactInventory(root string, pins []string) error {
	if err := privateDir(root); err != nil {
		return err
	}
	want := make(map[string]bool, len(pins))
	for _, pin := range pins {
		if !ValidRelease(pin) || want[pin[7:]] {
			return badIntegrity()
		}
		want[pin[7:]] = true
	}
	d, err := os.Open(root)
	if err != nil {
		return err
	}
	defer d.Close()
	names, err := d.Readdirnames(len(want) + 1)
	if err != nil && err != io.EOF || len(names) != len(want) {
		return badIntegrity()
	}
	for _, name := range names {
		if !want[name] {
			return badIntegrity()
		}
	}
	return nil
}

// PublishSet makes a fully verified, private release tree visible before
// the DB that refers to it. Both names are on the same volume.
func PublishSet(ctx context.Context, dest string, build func(string) error) error {
	parent := filepath.Dir(dest)
	stage, err := stageDirectory(parent)
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err = build(stage); err != nil {
		return err
	}
	if err = syncDirectory(stage); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = publishDirectory(stage, dest); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fault.New("CONFLICT", "backup.artifacts-exist")
		}
		return err
	}
	if err = syncDirectory(parent); err != nil {
		return fault.New("COMMIT_UNKNOWN", "backup.artifact-publication")
	}
	return nil
}

func Load(ctx context.Context, profile Profile, root, id, release string) (*Bundle, error) {
	if !ValidRelease(release) || privateDir(root) != nil {
		return nil, fault.New("DEPENDENCY_BLOCKED", "plugin.artifact-missing")
	}
	path := filepath.Join(root, release[7:])
	b, err := Read(ctx, profile, id, release, path)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fault.New("DEPENDENCY_BLOCKED", "plugin.artifact-missing")
	}
	return b, nil
}

// Publish syncs the private tree before making the content address visible.
// S3 may register it only after the destination parent has also been synced.
func (b *Bundle) Publish(ctx context.Context, profile Profile, root string) error {
	if err := createPrivateDir(root); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if err := privateDir(root); err != nil {
		return err
	}
	if err := syncDirectory(filepath.Dir(root)); err != nil {
		return err
	}
	dest := filepath.Join(root, b.Release[7:])
	if _, err := os.Lstat(dest); err == nil {
		if _, err = Load(ctx, profile, root, b.ID, b.Release); err != nil {
			return err
		}
		return syncDirectory(root)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Include unpublished crash remnants in the disk budget.
	d, err := os.Open(root)
	if err != nil {
		return err
	}
	names, err := d.Readdirnames(32)
	_ = d.Close()
	if err != nil && err != io.EOF {
		return err
	}
	if len(names) >= 32 {
		return fault.New("RESOURCE_EXHAUSTED", "plugin.release-limit")
	}
	stage, err := stageDirectory(root)
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err = os.Mkdir(filepath.Join(stage, "contracts"), 0700); err != nil {
		return err
	}
	for name, data := range b.files {
		if err = ctx.Err(); err != nil {
			return err
		}
		f, err := os.OpenFile(filepath.Join(stage, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		if _, err = f.Write(data); err == nil {
			err = f.Sync()
		}
		if e := f.Close(); err == nil {
			err = e
		}
		if err != nil {
			return err
		}
	}
	if err = syncDirectory(filepath.Join(stage, "contracts")); err != nil {
		return err
	}
	if err = syncDirectory(stage); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = publishDirectory(stage, dest); err != nil {
		return err
	}
	return syncDirectory(root)
}
