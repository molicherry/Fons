//go:build !linux && !windows && fons_wasm

package artifact

import (
	"context"

	"fons.dev/fons/internal/fault"
)

// Until native durable publication is qualified, reject the optional profile
// before migration. The F1 Windows Host is unaffected.
func unavailable() error { return fault.New("UNSUPPORTED_VERSION", "plugin.publication-unavailable") }
func Read(context.Context, Profile, string, string, string) (*Bundle, error) {
	return nil, unavailable()
}
func Load(context.Context, Profile, string, string, string) (*Bundle, error) {
	return nil, unavailable()
}
func (*Bundle) Publish(context.Context, Profile, string) error { return unavailable() }
