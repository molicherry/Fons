//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"math"
	"math/bits"
	"testing"
	"time"
)

// Only the load driver uses this clock. The frame, request, admission and
// lifecycle deadlines continue to use the normal runtime clock.
type requestClock struct {
	Source    string `json:"source"`
	Frequency int64  `json:"ticks_per_second"`
	now       func() int64
}

// Subtract before converting so a large uptime cannot cost us precision.
// A failed read, an invalid interval or an overflow must fail measurement.
func (c requestClock) elapsed(start int64) time.Duration {
	end := c.now()
	if c.Frequency <= 1000 || start < 0 || end <= start {
		return 0
	}
	hi, lo := bits.Mul64(uint64(end-start), uint64(time.Second))
	if hi >= uint64(c.Frequency) {
		return 0
	}
	ns, _ := bits.Div64(hi, lo, uint64(c.Frequency))
	if ns > math.MaxInt64 {
		return 0
	}
	return time.Duration(ns)
}

func TestNativeRequestClock(t *testing.T) {
	for _, test := range []struct {
		start, end, hz int64
		want           time.Duration
	}{
		{1 << 60, 1<<60 + 5_480, 10_000_000, 548 * time.Microsecond},
		{0, 2_000_000, 1_000_000_000, 2 * time.Millisecond},
		{0, 36_000_000_000, 10_000_000, time.Hour},
		{0, 1, 10_000_000, 100 * time.Nanosecond},
		{1, 1, 10_000_000, 0}, {-1, 1, 10_000_000, 0}, {1, -1, 10_000_000, 0},
		{2, 1, 10_000_000, 0}, {1, 2, 0, 0}, {1, 2, 1000, 0},
		{0, math.MaxInt64, 1001, 0}, {0, math.MaxInt64, 999_999_999, 0},
	} {
		c := requestClock{Frequency: test.hz, now: func() int64 { return test.end }}
		if got := c.elapsed(test.start); got != test.want {
			t.Fatalf("counter conversion %+v gave %v", test, got)
		}
	}
	c := nativeRequestClock()
	first := c.now()
	if first < 0 || c.Frequency <= 1000 {
		t.Fatal("invalid native request clock")
	}
	previous := first
	for range 1024 {
		tick := c.now()
		if tick < previous {
			t.Fatal("native counter went backwards")
		}
		previous = tick
	}
	time.Sleep(3 * time.Millisecond)
	if c.elapsed(first).Microseconds() <= 0 {
		t.Fatal("no counter progress")
	}
	t.Logf("A12 clock source=%s ticks_per_second=%d", c.Source, c.Frequency)
}
