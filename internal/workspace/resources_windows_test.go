//go:build fons_recovery && fons_data && fons_web && windows

package workspace

import (
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func nativeRequestClock() requestClock {
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	counter := kernel.NewProc("QueryPerformanceCounter")
	read := func(p *windows.LazyProc) int64 {
		var value int64
		if ok, _, _ := p.Call(uintptr(unsafe.Pointer(&value))); ok == 0 {
			return -1
		}
		return value
	}
	return requestClock{Source: "QueryPerformanceCounter", Frequency: read(kernel.NewProc("QueryPerformanceFrequency")), now: func() int64 { return read(counter) }}
}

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
