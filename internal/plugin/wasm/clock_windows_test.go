//go:build fons_wasm && windows

package wasm

import (
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The system tick can be longer than a fresh instance's entire lifetime.
// Use the same monotonic high-resolution Windows clock as the native client.
func startABITimer(t *testing.T) func() time.Duration {
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	counter := kernel.NewProc("QueryPerformanceCounter")
	read := func(proc *windows.LazyProc) int64 {
		t.Helper()
		var value int64
		if ok, _, err := proc.Call(uintptr(unsafe.Pointer(&value))); ok == 0 {
			t.Fatal(err)
		}
		return value
	}
	hz := read(kernel.NewProc("QueryPerformanceFrequency"))
	if hz <= 0 {
		t.Fatal("invalid Windows performance counter frequency")
	}
	start := read(counter)
	return func() time.Duration {
		ticks := read(counter) - start
		return time.Duration(float64(ticks) / float64(hz) * float64(time.Second))
	}
}
