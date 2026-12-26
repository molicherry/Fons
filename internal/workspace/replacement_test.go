//go:build fons_data || fons_web

package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
)

// Extend the existing replay fixtures with distinct operations targeting
// the same missing row and then the same revision, across real write paths.
func competeReplacements(t *testing.T, h *Host) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	editor := actor{name: "race", edit: true}
	w, err := h.window(ctx, editor)
	if err != nil {
		t.Fatal(err)
	}
	const callers = 6
	for revision := range 2 {
		var operations [callers]string
		var results [callers]core.Result
		var failures [callers]error
		entered, release := make(chan struct{}, callers), make(chan struct{})
		var group sync.WaitGroup
		for i := range callers {
			operations[i] = fmt.Sprint(w.WindowEpoch, ".", w.NowMS, ".", core.Identity())
			group.Go(func() {
				a := editor
				a.current = sync.OnceValue(func() error {
					entered <- struct{}{}
					select {
					case <-release:
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				})
				input := json.RawMessage(fmt.Sprintf(`{"record_id":"race","expected_revision":"%d","text":"v%d"}`, revision, i))
				results[i], failures[i] = h.invoke(ctx, a, operations[i], input)
			})
		}
		for range callers {
			select {
			case <-entered:
			case <-ctx.Done():
				group.Wait()
				t.Fatal("admission", ctx.Err())
			}
		}
		close(release)
		group.Wait()
		winners := 0
		for i, err := range failures {
			saved, e := h.result(ctx, editor, operations[i])
			if err == nil {
				winners++
				if e != nil || saved.OperationID != operations[i] || string(saved.Value) != string(results[i].Value) {
					t.Fatal("missing winning receipt", e)
				}
			} else if fault.Public(err).Code != "CONFLICT" || e == nil || fault.Public(e).Code != "NOT_FOUND" {
				t.Fatal("losing operation", err, e)
			}
		}
		if winners != 1 {
			t.Fatal("successful mutations", winners)
		}
	}
}
