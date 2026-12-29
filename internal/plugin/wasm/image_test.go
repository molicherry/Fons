//go:build fons_wasm

package wasm

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"fons.dev/fons/internal/fault"
)

func preparedImage(t *testing.T, h *Host, release string, data []byte) *Program {
	t.Helper()
	p, err := h.CompileRelease(t.Context(), release, data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { <-p.Retire() })
	return p
}

func TestDisabledImageOwnership(t *testing.T) {
	h := NewHost()
	pin := request().Provider.Release
	other := "sha256:" + strings.Repeat("1", 64)
	data := commandModule(43, nil, false)
	anchor := preparedImage(t, h, other, data)
	p := preparedImage(t, h, pin, data)
	original := p.image
	// Occupy scheduler slots without starting a guest. The waiter retains a
	// reference to this admission object before its image is transferred.
	for range maxPerProvider {
		if err := p.acquire(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	result := make(chan error, 1)
	go func() { _, err := p.Invoke(t.Context(), request(), allow, nil); result <- err }()
	deadline := time.Now().Add(time.Second)
	for len(h.queued) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("expected queued call")
		}
		time.Sleep(time.Millisecond)
	}
	<-p.Disable()
	if p.image != nil || h.spare != original || len(h.programs) != 2 {
		t.Fatal("image ownership or budget")
	}
	fresh := preparedImage(t, h, pin, data)
	if fresh == p || fresh.local == p.local || fresh.image != original || h.spare != nil || len(h.programs) != 2 {
		t.Fatal("expected only image reuse")
	}
	for range maxPerProvider {
		p.release()
	}
	if err := <-result; fault.Public(err).Reason != "plugin.retired" {
		t.Fatal("stale queue entered replacement", err)
	}
	<-p.Retire()
	<-fresh.Disable()
	// Identical bytes cannot authorize sharing between releases.
	different := preparedImage(t, h, other, data)
	if different.image == original || different.image == anchor.image || len(h.programs) != 2 {
		t.Fatal("release mismatch")
	}
	prev := different.image
	<-different.Disable()
	changed := preparedImage(t, h, other, commandModule(44, nil, false))
	if changed.image == prev {
		t.Fatal("module mismatch")
	}
	<-changed.Disable()
	if p, err := h.CompileRelease(t.Context(), other, []byte("invalid")); p != nil || err == nil || h.spare != nil || len(h.programs) != 1 {
		t.Fatal("failed replacement retained", err)
	}
	<-anchor.Disable()
	if len(h.programs) != 0 || h.spare != nil {
		t.Fatal("last program retained")
	}
}

func TestDisabledImageBudget(t *testing.T) {
	h := NewHost()
	data := commandModule(43, nil, false)
	pin := request().Provider.Release
	var live []*Program
	for range maxPrograms {
		live = append(live, preparedImage(t, h, pin, data))
	}
	if _, err := h.CompileRelease(t.Context(), pin, data); fault.Public(err).Reason != "plugin.resource-limit" {
		t.Fatal(err)
	}
	first := live[0].image
	<-live[0].Disable()
	if h.spare != first || len(h.programs) != maxPrograms {
		t.Fatal("spare not charged")
	}
	second := live[1].image
	<-live[1].Disable()
	if h.spare != second || len(h.programs) != maxPrograms-1 {
		t.Fatal("second spare did not evict the first")
	}
	h.buffers <- new(startupBlock)
	for _, p := range live[2:] {
		<-p.Retire()
	}
	if h.spare != nil || len(h.programs)+len(h.buffers) != 0 {
		t.Fatal("shutdown retained resources")
	}
}

func TestDisableDuringQuery(t *testing.T) {
	h := NewHost()
	pin := request().Provider.Release
	preparedImage(t, h, pin, commandModule(43, nil, false))
	p := preparedImage(t, h, pin, buildGuest(t, "lookup"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := p.Invoke(ctx, request(), allow, func(c context.Context, _ string, _ string, _ json.RawMessage) (json.RawMessage, error) {
			close(entered)
			<-c.Done()
			return nil, c.Err()
		})
		done <- err
	}()
	select {
	case <-entered:
	case err := <-done:
		t.Fatal("query did not start", err)
	}
	drained := p.Disable()
	select {
	case <-drained:
		t.Fatal("active program released")
	default:
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	<-drained
	if h.spare != nil || len(h.programs) != 1 || len(h.running) != 0 {
		t.Fatal("saved a busy image")
	}
}
