//go:build fons_wasm && fons_cost && windows

package wasm

import (
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func peakKiB(t *testing.T) int64 {
	// PROCESS_MEMORY_COUNTERS on amd64, including PeakWorkingSetSize.
	var mem struct {
		Size, Faults uint32
		Peak         uintptr
		Rest         [7]uintptr
	}
	mem.Size = uint32(unsafe.Sizeof(mem))
	proc := windows.NewLazySystemDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")
	if ok, _, err := proc.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&mem)), uintptr(mem.Size)); ok == 0 {
		t.Fatal(err)
	}
	return (int64(mem.Peak) + 1023) / 1024
}
