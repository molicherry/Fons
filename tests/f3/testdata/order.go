// A test-only overlay observes one record commit per linked HTTP call.
package phaseprobe

import (
	"context"
	"time"
)

type publication struct {
	inserted  time.Time
	allocated time.Time
}

// These fields belong to one command goroutine. Only aggregate intervals
// leave that goroutine. No transaction or input data is retained.
func Inserted(ctx context.Context) {
	if s, ok := ctx.Value(sampleKey{}).(*sample); ok {
		if !s.inserted.IsZero() {
			panic("duplicate receipt")
		}
		s.inserted = time.Now()
	}
}

func Allocated(ctx context.Context) {
	if s, ok := ctx.Value(sampleKey{}).(*sample); ok {
		if !s.allocated.IsZero() {
			panic("duplicate allocation")
		}
		s.allocated = time.Now()
	}
}

func BeforeCommit(ctx context.Context) {
	s, ok := ctx.Value(sampleKey{}).(*sample)
	if !ok || s.inserted.IsZero() && s.allocated.IsZero() {
		return
	}
	if s.inserted.IsZero() || s.allocated.IsZero() {
		panic("incomplete event or receipt")
	}
	order := "stream_before_receipt"
	if s.allocated.After(s.inserted) {
		order = "stream_after_receipt"
	}
	Observe(context.Background(), order, s.allocated)
}

func Committed(ctx context.Context) {
	if s, ok := ctx.Value(sampleKey{}).(*sample); ok && !s.allocated.IsZero() {
		Observe(context.Background(), "through_commit", s.allocated)
	}
}
