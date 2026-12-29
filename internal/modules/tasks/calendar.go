//go:build fons_data

package tasks

import (
	"archive/zip"
	"bytes"
	"context"
	_ "embed"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"fons.dev/fons/internal/fault"
	ex "fons.dev/fons/internal/modules/execution"
)

const TZVersion = "2025c"
const minute = int64(60_000)

// IANA public-domain data from Go 1.26.0 lib/time/zoneinfo.zip. Loading the
// exact bytes prevents an OS update or ZONEINFO override changing firings.
//
//go:embed zoneinfo.zip
var zones []byte

func location(name string) (*time.Location, error) {
	if name == "UTC" {
		return time.UTC, nil
	}
	if name == "" || name == "Local" || len(name) > 128 || strings.Contains(name, "..") {
		return nil, errors.New("unknown zone")
	}
	z, e := zip.NewReader(bytes.NewReader(zones), int64(len(zones)))
	if e != nil {
		return nil, e
	}
	file, e := z.Open(name)
	if e != nil {
		return nil, e
	}
	defer file.Close()
	data, e := io.ReadAll(io.LimitReader(file, 65536))
	if e != nil {
		return nil, e
	}
	return time.LoadLocationFromTZData(name, data)
}

type calendar struct {
	zone   *time.Location
	fields [5]uint64
}

func decimal(s string) (int, bool) {
	if len(s) == 0 || len(s) > 9 || strings.Trim(s, "0123456789") != "" {
		return 0, false
	}
	v, e := strconv.Atoi(s)
	return v, e == nil
}
func field(s string, lo, hi int) (mask uint64, valid bool) {
	for _, part := range strings.Split(s, ",") {
		base, skip, hasStep := strings.Cut(part, "/")
		step := 1
		if hasStep {
			var ok bool
			step, ok = decimal(skip)
			if !ok || step <= 0 {
				return 0, false
			}
		}
		start, end := lo, hi
		if base != "*" {
			a, b, rng := strings.Cut(base, "-")
			var ok bool
			start, ok = decimal(a)
			if !ok {
				return 0, false
			}
			if rng {
				end, ok = decimal(b)
				if !ok {
					return 0, false
				}
			} else if !hasStep {
				end = start
			}
		}
		if start < lo || start > end || end > hi {
			return 0, false
		}
		for n := start; n <= end; n += step {
			mask |= uint64(1) << n
		}
	}
	return mask, mask != 0
}

func parseCalendar(v Schedule) (calendar, error) {
	var result calendar
	bad := fault.New("INVALID_ARGUMENT", "schedule.cron-v1")
	parts := strings.Fields(v.Expression)
	if len(v.Expression) > 512 || len(parts) != 5 || parts[2] != "*" && parts[4] != "*" || v.Limit < 1 || v.Limit > ex.Batch ||
		v.Policy != "skip" && v.Policy != "coalesce" && v.Policy != "bounded-catch-up" {
		return result, bad
	}
	for i, bounds := range [][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 6}} {
		mask, ok := field(parts[i], bounds[0], bounds[1])
		if !ok {
			return result, bad
		}
		result.fields[i] = mask
	}
	zone, e := location(v.Zone)
	if e != nil {
		return result, bad
	}
	result.zone = zone
	return result, nil
}
func (cal calendar) matches(ms int64) bool {
	t := time.UnixMilli(ms).In(cal.zone)
	for i, v := range [5]int{t.Minute(), t.Hour(), t.Day(), int(t.Month()), int(t.Weekday())} {
		if cal.fields[i]&(uint64(1)<<v) == 0 {
			return false
		}
	}
	return true
}

// Compute outside the transaction from a revisioned snapshot. Coalescing
// scans backwards for the latest instant across the full missed interval.
// A bounded scan never advances past an unfilled firing.
func evaluate(ctx context.Context, v Schedule, from, now int64) (due []int64, until int64, err error) {
	cal, err := parseCalendar(v)
	if err != nil {
		return nil, from, err
	}
	if now <= from {
		return nil, from, nil
	}
	if now-from == minute {
		if cal.matches(now) {
			due = append(due, now)
		}
		return due, now, nil
	}
	if v.Policy == "skip" {
		return nil, now, nil
	}
	if now-from > 527040*minute {
		return nil, from, fault.New("RESOURCE_EXHAUSTED", "schedule.lag")
	}
	if v.Policy == "coalesce" {
		for end := now; end > from; {
			if err = ctx.Err(); err != nil {
				return nil, from, err
			}
			start := max(from, end-10080*minute)
			for t := end; t > start; t -= minute {
				if cal.matches(t) {
					return []int64{t}, now, nil
				}
			}
			end = start
		}
		return nil, now, nil
	}
	until = min(now, from+10080*minute)
	for t := from + minute; t <= until; t += minute {
		if cal.matches(t) {
			due = append(due, t)
			if len(due) == v.Limit {
				return due, t, nil
			}
		}
	}
	return due, until, nil
}
