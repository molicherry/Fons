package install

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"fons.dev/fons/tools/internal/format"
)

const maxData = 256 << 20

var dataName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

func checkSlot(root, key string) error {
	for _, path := range []string{filepath.Join(root, "slots"), slotDir(root, key), dataDir(root, key)} {
		if err := owned(path, true); err != nil {
			return err
		}
	}
	return nil
}

func storageLock(root, key string) (*os.File, error) {
	if err := checkSlot(root, key); err != nil {
		return nil, err
	}
	return lock(filepath.Join(dataDir(root, key), database+".lock"), false)
}

// snapshot includes every closed SQLite companion and the selected Web store.
// A live lock is never copied or unlinked. The caller holds the source lock.
// A second digest on the destination detects a changed or incomplete copy.
func snapshot(dir, dest string) (string, error) { return inspectData(dir, dest, true) }

// A normal launch checks structure and permissions without hashing the
// entire database. Maintenance always checks the full content.
func inspectData(dir, dest string, contents bool) (string, error) {
	if dest != "" {
		if err := os.Mkdir(dest, 0700); err != nil {
			return "", err
		}
	}
	sum := sha256.New()
	total, count, db := int64(0), 0, false
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == dir {
			return owned(path, true)
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		if name == database+".lock" {
			return nil
		}
		count++
		if count > 2048 || strings.Count(name, "/") > 10 || !dataName.MatchString(d.Name()) || strings.HasSuffix(d.Name(), ".") {
			return errors.New("unsupported data tree")
		}
		switch name {
		case database:
			db = true
		case database + "-wal", database + "-shm", database + "-journal":
		case database + ".web":
			if !d.IsDir() {
				return errors.New("expected a Web directory")
			}
		default:
			if !strings.HasPrefix(name, database+".web/") {
				return errors.New("unmanaged file in data directory")
			}
		}
		if d.IsDir() && name != database+".web" && !strings.HasPrefix(name, database+".web/") {
			return errors.New("invalid data directory")
		}
		if err = owned(path, d.IsDir()); err != nil {
			return err
		}
		out := filepath.Join(dest, rel)
		if d.IsDir() {
			// The SDK creates both the Web root and release directories
			// with protected DACLs on Windows. Inherited ACLs do not qualify.
			if err := privateDir(path); err != nil {
				return fmt.Errorf("unsafe Web store: %w", err)
			}
			fmt.Fprintf(sum, "d %s\n", name)
			if dest != "" {
				if err := createPrivateDir(out); err != nil {
					return err
				}
				return privateDir(out)
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if name == database && info.Size() < 100 || info.Size() > maxData-total {
			return errors.New("invalid database or data exceeds 256 MiB")
		}
		total += info.Size()
		if !contents {
			return nil
		}
		fmt.Fprintf(sum, "f %s %d\n", name, info.Size())
		f, err := format.Open(path, info.Size())
		if err != nil {
			return err
		}
		defer f.Close()
		var writer io.Writer = sum
		var target *os.File
		if dest != "" {
			target, err = os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			writer = io.MultiWriter(sum, target)
		}
		n, err := io.Copy(writer, io.LimitReader(f, info.Size()+1))
		if target != nil {
			err = errors.Join(err, target.Sync(), target.Close())
		}
		if err != nil {
			return err
		}
		if n != info.Size() {
			return errors.New("data changed while copying")
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if !db {
		return "", errors.New("missing application database")
	}
	if !contents {
		return "", nil
	}
	digest := hex.EncodeToString(sum.Sum(nil))
	if dest != "" {
		other, err := snapshot(dest, "")
		if err != nil || other != digest {
			return "", errors.New("data copy failed verification")
		}
	}
	return digest, nil
}

func identity(m format.Manifest, pin string) release {
	return release{Project: m.Project, Package: pin, Manifest: format.Hash(m.Bytes()),
		Program: m.Entry(m.Program()).SHA, Editor: m.Entry("web/editor/integrity.json").SHA}
}

type packageData struct {
	manifest format.Manifest
	files    format.Payload
	release  release
}

func readPackage(path, pin string) (packageData, error) {
	var p packageData
	raw, err := format.Read(path, format.MaxArchive)
	if err != nil {
		return p, err
	}
	p.manifest, p.files, err = format.Decode(raw, pin)
	if err != nil {
		return p, err
	}
	p.release = identity(p.manifest, pin)
	return p, nil
}

func codeInventory(m format.Manifest) map[string]bool {
	allowed := map[string]bool{format.ManifestName: false}
	for _, e := range m.Entries {
		p := filepath.FromSlash(e.Name)
		allowed[p] = false
		for dir := filepath.Dir(p); dir != "."; dir = filepath.Dir(dir) {
			allowed[dir] = true
		}
	}
	return allowed
}

// verifyCode permits missing files only when resuming a tombstoned removal.
// Even in that case extra paths, links and changed contents are refused.
func verifyCode(dir string, r release, partial, copyFiles bool) (packageData, error) {
	var p packageData
	if err := owned(dir, true); err != nil {
		return p, err
	}
	path := filepath.Join(dir, format.ManifestName)
	if err := owned(path, false); err != nil {
		return p, err
	}
	b, err := format.Read(path, format.MaxManifest)
	if err != nil {
		return p, err
	}
	if format.Hash(b) != r.Manifest || format.Canonical(b, &p.manifest, false) != nil || p.manifest.Check() != nil || identity(p.manifest, r.Package) != r {
		return p, errors.New("installed manifest mismatch")
	}
	p.release = r
	allowed := codeInventory(p.manifest)
	if copyFiles {
		p.files = format.Payload{}
	}
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == dir {
			return err
		}
		name, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		wantDir, ok := allowed[name]
		if !ok || wantDir != d.IsDir() {
			return errors.New("unmanaged entry in installed code")
		}
		delete(allowed, name)
		if err = owned(path, d.IsDir()); err != nil {
			return err
		}
		if d.IsDir() || name == format.ManifestName {
			return nil
		}
		e := p.manifest.Entry(filepath.ToSlash(name))
		if copyFiles {
			body, err := format.Read(path, int64(e.Size))
			if err != nil || format.Hash(body) != e.SHA {
				return errors.New("installed file mismatch")
			}
			p.files[e.Name] = body
		} else {
			digest, err := format.FileHash(path, int64(e.Size))
			if err != nil || digest != e.SHA {
				return errors.New("installed file mismatch")
			}
		}
		return nil
	})
	if err != nil {
		return p, err
	}
	if !partial && len(allowed) > 0 {
		return p, errors.New("missing installed file")
	}
	return p, nil
}

func flushTree(root string) error {
	var dirs []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			dirs = append(dirs, path)
			return nil
		}
		if err := owned(path, false); err != nil {
			return err
		}
		// Expand has already flushed every newly created program file. Never
		// reopen executable images for write after the restart probe.
		if strings.HasPrefix(path, filepath.Join(root, "code")+string(filepath.Separator)) {
			return nil
		}
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			return err
		}
		return errors.Join(f.Sync(), f.Close())
	})
	if err != nil {
		return err
	}
	slices.Reverse(dirs)
	for _, d := range dirs {
		if err := syncDirectory(d); err != nil {
			return err
		}
	}
	return nil
}
