//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package recovery

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"regexp"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/plugin/artifact"
	"fons.dev/fons/internal/storage"
)

const (
	ManifestName    = "manifest.json"
	ManifestPinName = "manifest.sha256"
	InventoryName   = "workspace.aes"
	MaxMetadata     = 2 << 20
)

var keyName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,95}$`)

func Invalid(part string) error { return fault.New("NOT_READY", "recovery."+part) }

type Bundle struct {
	Dir  string
	Key  Key
	ID   string
	aead cipher.AEAD
}

func Bind(dir, id, keyID, secret string) (Bundle, error) {
	if !keyName.MatchString(keyID) || len(secret) != 64 {
		return Bundle{}, Invalid("key")
	}
	var raw [32]byte
	if _, e := hex.Decode(raw[:], []byte(secret)); e != nil || raw == [32]byte{} {
		return Bundle{}, Invalid("key")
	}
	block, e := aes.NewCipher(raw[:])
	if e != nil {
		return Bundle{}, e
	}
	aead, e := cipher.NewGCMWithRandomNonce(block)
	return Bundle{dir, Key{keyID, "aes-256-gcm/v1", "env:FONS_RECOVERY_KEY"}, id, aead}, e
}
func (b Bundle) binding(name string) []byte {
	return []byte("backup/v1\x00" + b.ID + "\x00" + b.Key.ID + "\x00" + name)
}

// Each sealed file has a library-generated nonce. Its associated data also
// binds it to one backup, key version and position. Only locally generated
// object names are permitted as arguments, never paths from a manifest.
func (b Bundle) Save(name string, data []byte) (File, error) {
	if len(data) == 0 || len(data) > storage.MaxSnapshot {
		return File{}, storage.ErrSnapshotLimit
	}
	sealed := b.aead.Seal(nil, nil, data, b.binding(name))
	if err := local.PublishFile(filepath.Join(b.Dir, name), sealed, 0600); err != nil {
		return File{}, err
	}
	return File{"fons.workspace", name, Digest(sealed), int64(len(sealed))}, nil
}
func (b Bundle) Load(name, digest string, limit int) ([]byte, error) {
	if limit <= 0 || limit > storage.MaxSnapshot {
		return nil, storage.ErrSnapshotLimit
	}
	sealed, err := artifact.OfflineFile(b.Dir, name, int64(limit+b.aead.Overhead()))
	if err != nil || Digest(sealed) != digest {
		return nil, Invalid("snapshot")
	}
	data, err := b.aead.Open(sealed[:0], nil, sealed, b.binding(name))
	if err != nil || len(data) == 0 {
		return nil, Invalid("authentication")
	}
	return data, nil
}

func (b Bundle) Inventory(f File, v any) error {
	if f.Owner != "fons.workspace" || f.Ref != InventoryName {
		return Invalid("inventory")
	}
	data, e := b.Load(InventoryName, f.Digest, MaxMetadata)
	if e != nil {
		return e
	}
	if int64(len(data)+b.aead.Overhead()) != f.Size || jsonwire.StrictDecode(data, v) != nil {
		return Invalid("inventory")
	}
	return nil
}

func ReadManifest(dir, pin string) (Manifest, error) {
	var m Manifest
	data, e := artifact.OfflineFile(dir, ManifestName, MaxMetadata)
	if e != nil || Digest(data) != pin || jsonwire.StrictDecode(data, &m) != nil {
		return m, Invalid("manifest")
	}
	return m, nil
}

// EncodeManifest freezes the exact bytes before exporting the independent
// pin. Publish these same bytes only after all final checks succeed.
func EncodeManifest(m Manifest) ([]byte, error) {
	data, e := json.MarshalIndent(m, "", "  ")
	if e != nil || len(data) >= MaxMetadata {
		return nil, Invalid("manifest")
	}
	return append(data, '\n'), nil
}
