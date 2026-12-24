//go:build fons_recovery && fons_data && fons_web && windows

package workspace

import (
	"golang.org/x/sys/windows"
	"testing"
	"unsafe"
)

var processMemory = windows.NewLazySystemDLL("psapi.dll").NewProc("GetProcessMemoryInfo")
var processHandles = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessHandleCount")

func processUsage(t *testing.T) (rss, peak, handles int64) {
	t.Helper()
	var usage struct {
		Size, Faults     uint32
		Peak, WorkingSet uintptr
		QuotaAndPaging   [6]uintptr
	}
	usage.Size = uint32(unsafe.Sizeof(usage))
	process := uintptr(windows.CurrentProcess())
	if ok, _, e := processMemory.Call(process, uintptr(unsafe.Pointer(&usage)), uintptr(usage.Size)); ok == 0 {
		t.Fatal(e)
	}
	var n uint32
	if ok, _, e := processHandles.Call(process, uintptr(unsafe.Pointer(&n))); ok == 0 {
		t.Fatal(e)
	}
	return int64(usage.WorkingSet), int64(usage.Peak), int64(n)
}
