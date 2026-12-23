//go:build linux && fons_wasm

package artifact

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/plugin/wasm"
	"golang.org/x/sys/unix"
)

// A local operator supplies an absolute source directory and a separate
// approval pin. Only bytes copied from no-follow descriptors enter the bundle.
func Read(ctx context.Context, profile Profile, id, release, path string) (*Bundle, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || !ValidRelease(release) || !ValidID(id) {
		return nil, badManifest()
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, badIntegrity()
	}
	root := os.NewFile(uintptr(fd), path)
	defer root.Close()
	files := make(map[string][]byte, 6)
	if err = readDir(ctx, root, "", files); err != nil {
		return nil, err
	}
	return validate(profile, id, release, files)
}

func readDir(ctx context.Context, dir *os.File, prefix string, files map[string][]byte) error {
	names, err := dir.Readdirnames(7)
	if err != nil || len(names) > 6 {
		return badIntegrity()
	}
	for _, name := range names {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		key := prefix + name
		limit := maxMetadata
		flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
		switch key {
		case "contracts":
			flags |= unix.O_DIRECTORY
		case entry:
			limit = wasm.MaxModuleBytes
		case manifestName, integrityName, inputSchema, outputSchema, configSchema:
		default:
			return badIntegrity()
		}
		var st unix.Stat_t
		if unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
			return badIntegrity()
		}
		if key != "contracts" && (st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Size > int64(limit)) {
			return badIntegrity()
		}
		fd, err := unix.Openat(int(dir.Fd()), name, flags, 0)
		if err != nil {
			return badIntegrity()
		}
		f := os.NewFile(uintptr(fd), key)
		if key == "contracts" {
			err = readDir(ctx, f, "contracts/", files)
			_ = f.Close()
			if err != nil {
				return err
			}
			continue
		}
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 {
			_ = f.Close()
			return badIntegrity()
		}
		data, err := io.ReadAll(io.LimitReader(f, int64(limit+1)))
		_ = f.Close()
		if err != nil || len(data) > limit || files[key] != nil {
			return badIntegrity()
		}
		files[key] = data
	}
	return nil
}

func syncDirectory(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func privateDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return fault.New("FORBIDDEN", "plugin.private-directory")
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
	if err := os.Mkdir(root, 0700); err != nil && !errors.Is(err, os.ErrExist) {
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
	stage, err := os.MkdirTemp(root, ".stage-")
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
	if err = unix.Renameat2(unix.AT_FDCWD, stage, unix.AT_FDCWD, dest, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	return syncDirectory(root)
}
