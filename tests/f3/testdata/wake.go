// The paired HTTP overlay loads this file only for the clock comparison.
// Retain stage and time only. No operation, payload or SQL is exported.
package phaseprobe

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

var epoch time.Time
var startClock [3]int64
var longIntervals = make([][4]any, 0, 256)

func bracket() [3]int64 {
	var stamp unix.Timespec
	left := time.Since(epoch).Nanoseconds()
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &stamp); err != nil {
		panic(err)
	}
	return [3]int64{left, stamp.Nano(), time.Since(epoch).Nanoseconds()}
}

func openClock(name string) {
	if name == "seed" {
		epoch = time.Now()
		startClock = bracket()
	}
}

// Called with the phase lock held. Most 32-client requests spend tens of
// milliseconds waiting for earlier commits. Only retain their upper tail.
func observeClock(phase, stage string, began time.Time, elapsed time.Duration) {
	if elapsed < 10*time.Millisecond ||
		(stage == "invoke" || stage == "publish_wait") && elapsed < 100*time.Millisecond {
		return
	}
	if len(longIntervals) >= 32768 {
		panic("unexpected stall volume")
	}
	longIntervals = append(longIntervals, [4]any{phase, stage, began.Sub(epoch).Nanoseconds(), elapsed.Nanoseconds()})
}

func closeClock() {
	result := map[string]any{"start": startClock, "end": bracket(), "rows": longIntervals}
	data, err := json.Marshal(result)
	if err != nil {
		panic(err)
	}
	f := filepath.Join(os.Getenv("FONS_F3_REPORT"), "clock.json")
	if err = os.WriteFile(f, data, 0600); err != nil {
		panic(err)
	}
}
