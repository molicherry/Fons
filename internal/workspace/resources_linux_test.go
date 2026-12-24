//go:build fons_recovery && fons_data && fons_web && linux

package workspace

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func nativeRequestClock() requestClock {
	origin := time.Now()
	return requestClock{Source: "time.Since", Frequency: int64(time.Second), now: func() int64 { return time.Since(origin).Nanoseconds() }}
}

func processUsage(t *testing.T) (rss, peak, handles int64) {
	t.Helper()
	for _, line := range strings.Split(string(fileBytes(t, "/proc/self/status")), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 || (fields[0] != "VmRSS:" && fields[0] != "VmHWM:") {
			continue
		}
		n, e := strconv.ParseInt(fields[1], 10, 64)
		if e != nil || fields[2] != "kB" {
			t.Fatal("process memory counters")
		}
		if fields[0] == "VmRSS:" {
			rss = n * 1024
		} else {
			peak = n * 1024
		}
	}
	files, e := os.ReadDir("/proc/self/fd")
	if e != nil {
		t.Fatal(e)
	}
	return rss, peak, int64(len(files))
}
