//go:build fons_wasm && fons_cost && linux

package wasm

import (
	"testing"

	"golang.org/x/sys/unix"
)

func peakKiB(t *testing.T) int64 {
	var info unix.Rusage
	if err := unix.Getrusage(unix.RUSAGE_SELF, &info); err != nil {
		t.Fatal(err)
	}
	return info.Maxrss
}
