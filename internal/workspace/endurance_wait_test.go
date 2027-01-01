//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"fons.dev/fons/internal/fault"
)

// Only fixed labels and counts go in a failed lifecycle report. In
// particular a transport error may include a URL or a service address.
type loadFailure string

func (f loadFailure) Error() string { return string(f) }

func rejectedWrite(status int, data []byte) loadFailure {
	if status < 400 || status > 599 {
		return "unexpected-status"
	}
	var body struct {
		Error struct{ Code string }
	}
	code := "unknown"
	if json.Unmarshal(data, &body) == nil && fault.New(body.Error.Code, "").Code == body.Error.Code {
		code = body.Error.Code
	}
	return loadFailure(fmt.Sprintf("HTTP %d %s", status, code))
}

func loadOutcomes(failures []error) map[string]int {
	counts := make(map[string]int)
	for _, err := range failures {
		switch reason := err.(type) {
		case nil:
			counts["ok"]++
		case loadFailure:
			counts[string(reason)]++
		default:
			switch {
			case errors.Is(err, context.DeadlineExceeded):
				counts["client-deadline"]++
			case errors.Is(err, context.Canceled):
				counts["client-canceled"]++
			default:
				counts["transport"]++
			}
		}
	}
	return counts
}

// Counts cover the entire test process. One goroutine may contain more
// than one site. A truncated stack can omit a caller. Never retain raw
// frames, function names or goroutine identities.
type cycleSnapshot struct {
	AfterDispatchUS int64          `json:"after_dispatch_us"`
	CaptureUS       int64          `json:"capture_us"`
	Publishers      int            `json:"publishers_in_use"`
	Goroutines      int            `json:"goroutines"`
	Collected       bool           `json:"collected"`
	Sites           map[string]int `json:"sites"`
}

func cycleSite(name string) string {
	switch name {
	case "net/http.(*Transport).roundTrip":
		return "http-client"
	case "fons.dev/fons/internal/workspace.(*Host).invoke":
		return "host-invoke"
	case "fons.dev/fons/internal/workspace.(*operationLocks).acquire":
		return "operation-lock"
	case "fons.dev/fons/internal/core.(*WriteGroups).enter":
		return "publisher-queue"
	case "fons.dev/fons/internal/core.limit.take":
		return "admission"
	case "fons.dev/fons/internal/storage/postgres.(*Store).Verify":
		return "postgres-ownership"
	case "database/sql.(*Tx).Commit":
		return "sql-commit"
	case "database/sql.(*DB).conn":
		return "sql-connection"
	}
	switch {
	case strings.HasPrefix(name, "github.com/jackc/pgx/v5/pgconn."):
		return "postgres-driver"
	case strings.HasPrefix(name, "modernc.org/sqlite"):
		return "sqlite-driver"
	case strings.HasPrefix(name, "github.com/redis/go-redis/v9."):
		return "redis-driver"
	}
	return ""
}

func sampleCycle(dispatched time.Time, publishers chan struct{}) cycleSnapshot {
	start := time.Now()
	s := cycleSnapshot{AfterDispatchUS: start.Sub(dispatched).Microseconds(), Publishers: len(publishers)}
	records := make([]runtime.StackRecord, 512)
	s.Goroutines, s.Collected = runtime.GoroutineProfile(records)
	if s.Collected {
		s.Sites = make(map[string]int)
		for _, r := range records[:s.Goroutines] {
			seen := make(map[string]bool)
			frames := runtime.CallersFrames(r.Stack())
			for {
				frame, more := frames.Next()
				if site := cycleSite(frame.Function); site != "" && !seen[site] {
					s.Sites[site]++
					seen[site] = true
				}
				if !more {
					break
				}
			}
		}
	}
	s.CaptureUS = time.Since(start).Microseconds()
	return s
}

// Arm only once all writes in an active cycle have been dispatched. No
// sampling during seeding, throughput measurements or the idle phase.
func watchCycle(publishers chan struct{}, p95 time.Duration) func() *cycleSnapshot {
	dispatched := time.Now()
	done := make(chan cycleSnapshot, 1)
	timer := time.AfterFunc(p95+250*time.Millisecond, func() {
		done <- sampleCycle(dispatched, publishers)
	})
	return func() *cycleSnapshot {
		if timer.Stop() {
			return nil
		}
		s := <-done
		return &s
	}
}

func TestCycleFailureEvidence(t *testing.T) {
	const secret = "unstable-detail"
	encoded := []byte(`{"error":{"code":"COMMIT_UNKNOWN","message":"unstable-detail"}}`)
	outcomes := loadOutcomes([]error{
		nil, nil, rejectedWrite(503, encoded),
		rejectedWrite(500, []byte(`{"error":{"code":"unstable-detail"}}`)),
		rejectedWrite(500, []byte(secret)), rejectedWrite(301, encoded),
		fmt.Errorf("%s: %w", secret, context.DeadlineExceeded), context.Canceled,
		errors.New(secret), loadFailure("result-mismatch"), loadFailure("invalid-interval"),
	})
	want := map[string]int{"ok": 2, "HTTP 503 COMMIT_UNKNOWN": 1, "HTTP 500 unknown": 2,
		"unexpected-status": 1, "client-deadline": 1, "client-canceled": 1,
		"transport": 1, "result-mismatch": 1, "invalid-interval": 1}
	if len(outcomes) != len(want) {
		t.Fatal("unexpected categories")
	}
	for label, count := range want {
		if outcomes[label] != count {
			t.Fatal(label)
		}
	}

	slots := make(chan struct{}, 2)
	slots <- struct{}{}
	if stop := watchCycle(slots, time.Hour); stop() != nil {
		t.Fatal("sampled a completed cycle")
	}
	s := sampleCycle(time.Now(), slots)
	if !s.Collected || s.Goroutines < 1 || s.Publishers != 1 || len(slots) != 1 {
		t.Fatal("incomplete sample or consumed slot")
	}
	if cycleSite("database/sql.(*Tx).Commit") != "sql-commit" ||
		cycleSite("fons.dev/fons/internal/core.(*WriteGroups).enter") != "publisher-queue" ||
		cycleSite(secret) != "" {
		t.Fatal("site classification")
	}
}
