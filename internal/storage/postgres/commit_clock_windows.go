//go:build fons_data && windows

package postgres

import (
	"sync"
	"syscall"
	"unsafe"
)

type commitTime int64

// The Go 1.26 Windows interrupt clock can span an entire COMMIT in a
// single tick. Resolve the high-resolution counter on the first use.
var commitClock = sync.OnceValues(func() (*syscall.LazyProc, int64) {
	// This exact DLL name is registered as a system library by syscall.
	kernel := syscall.NewLazyDLL("kernel32.dll")
	counter := kernel.NewProc("QueryPerformanceCounter")
	hz := kernel.NewProc("QueryPerformanceFrequency")
	if counter.Find() != nil || hz.Find() != nil {
		return nil, 0
	}
	return counter, readTicks(hz)
})

func readTicks(proc *syscall.LazyProc) int64 {
	var n int64
	if ok, _, _ := proc.Call(uintptr(unsafe.Pointer(&n))); ok == 0 {
		return -1
	}
	return n
}

func startCommit() commitTime {
	counter, hz := commitClock()
	if hz <= 1000 {
		return -1
	}
	return commitTime(readTicks(counter))
}

func (s *Store) sampleCommit(start commitTime) {
	if start < 0 {
		return
	}
	counter, hz := commitClock()
	s.observeCommit(readTicks(counter)-int64(start), hz)
}
