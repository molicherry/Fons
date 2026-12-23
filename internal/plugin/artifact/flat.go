//go:build fons_web && (linux || windows)

package artifact

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var flatName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,79}\.(js|css|json)$`)
var device = regexp.MustCompile(`(?i)^(con|nul|prn|aux|com[0-9]|lpt[0-9])\.`)
var releasePattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

func IsRelease(s string) bool  { return releasePattern.MatchString(s) }
func flatHash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

type fileDigest struct {
	Size string `json:"size"`
	Hash string `json:"sha256"`
}
type flatIndex struct {
	Schema string                `json:"schema"`
	Files  map[string]fileDigest `json:"files"`
}
type Flat struct {
	release string
	index   flatIndex
	files   map[string][]byte
}

func (b *Flat) Release() string          { return b.release }
func (b *Flat) Bytes(name string) []byte { return b.files[name] }
func (b *Flat) Names() []string {
	out := make([]string, 0, len(b.files))
	for name := range b.files {
		out = append(out, name)
	}
	return out
}

// Drop the installation buffers. Live responses reopen one asset, verify
// those bytes against the original pinned index, and send that same buffer.
func (b *Flat) Compact() { b.files = nil }
func readFlat(dir *os.File, name string) ([]byte, error) {
	if !flatName.MatchString(name) || device.MatchString(name) {
		return nil, badIntegrity()
	}
	f, e := openFlatFile(dir, name)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	limit := int64(2 << 20)
	if strings.HasSuffix(name, ".json") {
		limit = 128 << 10
	}
	data, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil || len(data) == 0 || int64(len(data)) > limit {
		return nil, badIntegrity()
	}
	return data, nil
}
func (d fileDigest) matches(data []byte) bool {
	return d.Size == strconv.Itoa(len(data)) && d.Hash == flatHash(data)
}
func ReadFlat(ctx context.Context, path, release string) (*Flat, error) {
	if !IsRelease(release) || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, badIntegrity()
	}
	dir, e := openFlatDir(path)
	if e != nil {
		return nil, e
	}
	defer dir.Close()
	names, e := dir.Readdirnames(129)
	if e != nil || len(names) < 2 || len(names) > 128 {
		return nil, badIntegrity()
	}
	b := &Flat{release: release, files: map[string][]byte{}}
	index, e := readFlat(dir, "integrity.json")
	if e != nil || "sha256:"+flatHash(index) != release || jsonwire.StrictDecode(index, &b.index) != nil || b.index.Schema != "fons.integrity/v1" || len(b.index.Files)+1 != len(names) {
		return nil, badIntegrity()
	}
	b.files["integrity.json"] = index
	total := len(index)
	folded := map[string]bool{}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		lower := strings.ToLower(name)
		if folded[lower] {
			return nil, badIntegrity()
		}
		folded[lower] = true
		if name == "integrity.json" {
			continue
		}
		data, e := readFlat(dir, name)
		total += len(data)
		if e != nil || total > 8<<20 || !b.index.Files[name].matches(data) {
			return nil, badIntegrity()
		}
		b.files[name] = data
	}
	if len(b.files) != len(names) {
		return nil, badIntegrity()
	}
	return b, nil
}
func LoadFlat(ctx context.Context, root, release string) (*Flat, error) {
	if !IsRelease(release) || privateDir(root) != nil {
		return nil, badIntegrity()
	}
	return ReadFlat(ctx, filepath.Join(root, release[7:]), release)
}
func (b *Flat) Asset(root, name string) ([]byte, error) {
	item, ok := b.index.Files[name]
	if !ok || !strings.HasSuffix(name, ".js") && !strings.HasSuffix(name, ".css") {
		return nil, fault.New("NOT_FOUND", "asset.missing")
	}
	if privateDir(root) != nil {
		return nil, badIntegrity()
	}
	dir, e := openFlatDir(filepath.Join(root, b.release[7:]))
	if e != nil {
		return nil, e
	}
	defer dir.Close()
	data, e := readFlat(dir, name)
	if e != nil || !item.matches(data) {
		return nil, badIntegrity()
	}
	return data, nil
}
func (b *Flat) Publish(ctx context.Context, root string) error {
	if b.files == nil || !filepath.IsAbs(root) || !IsRelease(b.release) {
		return badIntegrity()
	}
	if e := createPrivateDir(root); e != nil && !errors.Is(e, os.ErrExist) {
		return e
	}
	if e := privateDir(root); e != nil {
		return e
	}
	if e := syncDirectory(filepath.Dir(root)); e != nil {
		return e
	}
	dest := filepath.Join(root, b.release[7:])
	if _, e := os.Lstat(dest); e == nil {
		if _, e = LoadFlat(ctx, root, b.release); e != nil {
			return e
		}
		return syncDirectory(root)
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	dir, e := openFlatDir(root)
	if e != nil {
		return e
	}
	names, e := dir.Readdirnames(32)
	dir.Close()
	if e != nil && e != io.EOF {
		return e
	}
	if len(names) >= 32 {
		return fault.New("RESOURCE_EXHAUSTED", "plugin.release-limit")
	}
	stage, e := stageDirectory(root)
	if e != nil {
		return e
	}
	defer os.RemoveAll(stage)
	for name, data := range b.files {
		if e = ctx.Err(); e != nil {
			return e
		}
		f, err := os.OpenFile(filepath.Join(stage, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		if _, err = f.Write(data); err == nil {
			err = f.Sync()
		}
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	if _, e = ReadFlat(ctx, stage, b.release); e != nil {
		return e
	}
	if e = syncDirectory(stage); e != nil {
		return e
	}
	if e = publishDirectory(stage, dest); e != nil {
		return e
	}
	if e = syncDirectory(root); e != nil {
		return fault.New("COMMIT_UNKNOWN", "asset.publication")
	}
	return nil
}
