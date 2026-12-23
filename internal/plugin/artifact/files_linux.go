//go:build linux && fons_wasm

package artifact

import (
	"context"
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

func createPrivateDir(path string) error { return os.Mkdir(path, 0700) }
func publishDirectory(stage, dest string) error {
	return unix.Renameat2(unix.AT_FDCWD, stage, unix.AT_FDCWD, dest, unix.RENAME_NOREPLACE)
}
