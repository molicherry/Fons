//go:build fons_web && (linux || windows)

package artifact

import (
	"context"
	"errors"
	"fons.dev/fons/internal/fault"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

type Collection struct {
	Removed  int `json:"removed"`
	Retained int `json:"retained"`
	Deferred int `json:"deferred"`
}

var stageName = regexp.MustCompile(`^\.stage-[A-Z2-7]{26}$`)

// CollectFlat runs only with exclusive publication rights and a verified
// keep set. A crash can leave an unreferenced, partially removed directory.
// The next pass can finish it without an index. Never descend recursively.
func CollectFlat(ctx context.Context, root string, keep map[string]bool, cutoff time.Time) (result Collection, err error) {
	if len(keep) == 0 || !filepath.IsAbs(root) || privateDir(root) != nil {
		return result, badIntegrity()
	}
	for pin := range keep {
		if !IsRelease(pin) {
			return result, badIntegrity()
		}
	}
	dir, e := openFlatDir(root)
	if e != nil {
		return result, e
	}
	names, e := dir.Readdirnames(33)
	dir.Close()
	if e != nil && e != io.EOF || len(names) > 32 {
		return result, badIntegrity()
	}
	store, e := os.OpenRoot(root)
	if e != nil {
		return result, e
	}
	defer store.Close()
	for _, name := range names {
		if e = ctx.Err(); e != nil {
			return result, e
		}
		pin := "sha256:" + name
		if keep[pin] {
			result.Retained++
			continue
		}
		if !IsRelease(pin) && !stageName.MatchString(name) {
			result.Deferred++
			continue
		}
		path := filepath.Join(root, name)
		info, e := store.Lstat(name)
		if e != nil || !info.IsDir() || info.ModTime().After(cutoff) || privateDir(path) != nil {
			result.Deferred++
			continue
		}
		if err := clearFlat(ctx, store, path, name); err != nil {
			result.Deferred++
			continue
		}
		result.Removed++
	}
	if result.Removed > 0 && syncDirectory(root) != nil {
		return result, fault.New("COMMIT_UNKNOWN", "web.collection")
	}
	return result, ctx.Err()
}

func clearFlat(ctx context.Context, root *os.Root, path, name string) error {
	dir, e := openFlatDir(path)
	if e != nil {
		return e
	}
	defer dir.Close()
	names, e := dir.Readdirnames(129)
	if e != nil && !errors.Is(e, io.EOF) || len(names) > 128 {
		return badIntegrity()
	}
	// Check the entire directory first. No child may be a link, a special
	// file, a directory, or a filename outside the flat artifact grammar.
	for _, child := range names {
		if !flatName.MatchString(child) || device.MatchString(child) {
			return badIntegrity()
		}
		f, e := openFlatFile(dir, child)
		if e != nil {
			return e
		}
		f.Close()
	}
	for _, child := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := root.Remove(filepath.Join(name, child)); err != nil {
			return err
		}
	}
	if err := dir.Close(); err != nil {
		return err
	}
	return root.Remove(name)
}
