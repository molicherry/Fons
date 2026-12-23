//go:build fons_wasm && windows

package artifact

import (
	"context"
	"fons.dev/fons/internal/plugin/wasm"
	"io"
	"os"
	"path/filepath"
)

func Read(ctx context.Context, profile Profile, id, release, path string) (*Bundle, error) {
	if !ValidID(id) || !ValidRelease(release) {
		return nil, badManifest()
	}
	root, err := openEntry(path, true)
	if err != nil {
		return nil, err
	}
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
		if err := ctx.Err(); err != nil {
			return err
		}
		key := prefix + name
		limit := maxMetadata
		switch key {
		case "contracts":
		case entry:
			limit = wasm.MaxModuleBytes
		case manifestName, integrityName, inputSchema, outputSchema, configSchema:
		default:
			return badIntegrity()
		}
		f, err := openEntry(filepath.Join(dir.Name(), name), key == "contracts")
		if err != nil {
			return err
		}
		if key == "contracts" {
			err = readDir(ctx, f, "contracts/", files)
			_ = f.Close()
			if err != nil {
				return err
			}
			continue
		}
		data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
		_ = f.Close()
		if err != nil || len(data) > limit || files[key] != nil {
			return badIntegrity()
		}
		files[key] = data
	}
	return nil
}
