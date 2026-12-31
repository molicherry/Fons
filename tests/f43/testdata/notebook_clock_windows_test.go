// Only the temporary Windows load driver uses this file. No Fons
// implementation packages or changes to the application are required.
package main

import (
	"math"
	"math/bits"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

var (
	rejectionTicks atomic.Int64
	clockDLL       = syscall.NewLazyDLL("kernel32.dll")
	counter        = clockDLL.NewProc("QueryPerformanceCounter")
	frequency      = clockValue(clockDLL.NewProc("QueryPerformanceFrequency"))
)

func clockValue(proc *syscall.LazyProc) int64 {
	var v int64
	if ok, _, _ := proc.Call(uintptr(unsafe.Pointer(&v))); ok == 0 || v < 0 {
		panic("invalid Windows notebook clock")
	}
	return v
}

func loadNow() int64 { return clockValue(counter) }

func loadSince(start int64) time.Duration {
	return interval(loadNow() - start)
}

func pressureSince(start int64) time.Duration {
	ticks := loadNow() - start
	rejectionTicks.Store(ticks)
	return interval(ticks)
}

func interval(ticks int64) time.Duration {
	if ticks <= 0 || frequency <= 1000 {
		panic("invalid notebook interval")
	}
	hi, lo := bits.Mul64(uint64(ticks), uint64(time.Second))
	if hi >= uint64(frequency) {
		panic("notebook interval overflow")
	}
	ns, _ := bits.Div64(hi, lo, uint64(frequency))
	if ns == 0 || ns > math.MaxInt64 {
		panic("invalid notebook duration")
	}
	return time.Duration(ns)
}

func TestMain(m *testing.M) {
	status := m.Run()
	if dir := os.Getenv("NOTEBOOK_EVIDENCE"); status == 0 && dir != "" {
		for name, value := range map[string]int64{"frequency": frequency, "rejection-ticks": rejectionTicks.Load()} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(strconv.FormatInt(value, 10)), 0600); err != nil {
				panic(err)
			}
		}
	}
	os.Exit(status)
}
