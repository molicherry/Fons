// Only the temporary Windows load driver uses this file. No Fons
// implementation packages or changes to the application are required.
package main

import (
	"math"
	"math/bits"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

var (
	clockDLL  = syscall.NewLazyDLL("kernel32.dll")
	counter   = clockDLL.NewProc("QueryPerformanceCounter")
	frequency = clockValue(clockDLL.NewProc("QueryPerformanceFrequency"))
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
	end := loadNow()
	if end <= start || frequency <= 1000 {
		panic("invalid notebook interval")
	}
	hi, lo := bits.Mul64(uint64(end-start), uint64(time.Second))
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
		if err := os.WriteFile(filepath.Join(dir, "frequency"), []byte(strconv.FormatInt(frequency, 10)), 0600); err != nil {
			panic(err)
		}
	}
	os.Exit(status)
}
