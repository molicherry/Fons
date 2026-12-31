// Test-only stage attribution for the Linux PostgreSQL HTTP diagnostic.
// A physical transaction is observed once. Every synthetic member still
// waits for that transaction and needs the shared stages on its own rank.
package phaseprobe

import (
	"context"
	"time"
)

type sharedKey struct{}

var recordCommit = [...]string{
	"", "record_commit_1", "record_commit_2", "record_commit_3",
	"record_commit_4", "record_commit_5", "record_commit_6",
}

func Share(parent context.Context, calls []context.Context) context.Context {
	if len(calls) < 2 || len(calls) >= len(recordCommit) {
		panic("unexpected publisher group")
	}
	for _, c := range calls {
		if c.Value(sampleKey{}) == nil {
			panic("unlinked group member")
		}
	}
	return context.WithValue(parent, sharedKey{}, calls)
}

func Each(ctx context.Context, f func(context.Context)) {
	if calls, ok := ctx.Value(sharedKey{}).([]context.Context); ok {
		for _, call := range calls {
			f(call)
		}
		return
	}
	f(ctx)
}

// Called under the existing sample lock. The normal single-call path has
// already charged its sample. Only shared physical work needs attribution.
func shareStage(ctx context.Context, name string, elapsed time.Duration) {
	calls, _ := ctx.Value(sharedKey{}).([]context.Context)
	for _, call := range calls {
		s := call.Value(sampleKey{}).(*sample)
		s.stages[name] += elapsed
	}
}

// Keep background ACKs and read-only transactions out of record counts.
// Count successful outer commits by width, independently of their callers.
func Record(ctx context.Context, width uint32, began time.Time) {
	calls, _ := ctx.Value(sharedKey{}).([]context.Context)
	n := len(calls)
	if n == 0 && ctx.Value(sampleKey{}) != nil {
		n = 1
	}
	if n == 0 || n >= len(recordCommit) || int(width) != n {
		panic("receipt count differs from linked HTTP calls")
	}
	Observe(context.Background(), recordCommit[n], began)
}
