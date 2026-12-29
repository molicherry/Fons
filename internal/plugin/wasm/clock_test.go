//go:build fons_wasm && !windows

package wasm

import (
	"testing"
	"time"
)

func startABITimer(_ *testing.T) func() time.Duration {
	start := time.Now()
	return func() time.Duration { return time.Since(start) }
}
