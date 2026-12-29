//go:build fons_wasm

package wasm

import (
	"context"
	"crypto/sha256"

	"github.com/tetratelabs/wazero"
)

// A Host has one ABI, wazero version, feature set and compiler configuration.
// Nothing is shared across Hosts or persisted. An image contains only compiled
// code and stateless Host imports. It has exactly one owner.
type imageKey struct {
	release string
	module  [sha256.Size]byte
}

type image struct {
	key  imageKey
	rt   wazero.Runtime
	code wazero.CompiledModule
}

// CompileRelease is called only after loading and verifying the entire bundle.
// Hash the original module, before any preparation of the compiler input.
func (h *Host) CompileRelease(ctx context.Context, release string, data []byte) (*Program, error) {
	if !ValidRelease(release) {
		return nil, invalid()
	}
	return h.compile(ctx, release, data)
}

func (h *Host) reserve(key imageKey) (*image, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if img := h.spare; img != nil {
		h.spare = nil
		if img.key == key {
			return img, nil
		}
		h.drop(img)
	}
	select {
	case h.programs <- struct{}{}:
		return &image{key: key}, nil
	default:
		return nil, exhausted()
	}
}

// A disabled image still counts against maxPrograms. Evict on a different
// compilation, a newer idle disable, or retirement of the last live program.
func (h *Host) releaseImage(img *image, keep bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.spare != nil && (keep || len(h.programs) == 2) {
		h.drop(h.spare)
		h.spare = nil
	}
	if keep && img.key.release != "" && len(h.programs) > 1 {
		h.spare = img
		return
	}
	h.drop(img)
}

// The caller holds h.mu. No guest is running in img.
func (h *Host) drop(img *image) {
	_ = img.rt.Close(context.Background())
	<-h.programs
	if len(h.programs) == 0 {
		h.buffers.drain()
	}
}
