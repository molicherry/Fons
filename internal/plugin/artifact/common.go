//go:build fons_wasm || fons_web

package artifact

import "fons.dev/fons/internal/fault"

func badIntegrity() error { return fault.New("INVALID_ARGUMENT", "plugin.integrity-failed") }
