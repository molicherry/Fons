package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	fons "fons.dev/fons/sdk/go"
	"fons.dev/fons/sdk/host"
)

func key() string { var b [32]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }

func sandbox(t *testing.T, name string) string {
	t.Helper()
	dir := t.TempDir()
	if root := os.Getenv("NOTEBOOK_EVIDENCE"); root != "" {
		dir = filepath.Join(root, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "book.db")
}

func settings(t *testing.T, name string) (host.Config, *policy, context.Context) {
	t.Helper()
	p, err := newPolicy(key(), key())
	if err != nil {
		t.Fatal(err)
	}
	c := config(sandbox(t, name), p)
	c.Create = true
	return c, p, context.WithValue(t.Context(), credential{}, p.editor)
}

func open(t *testing.T, c host.Config) *host.Host {
	t.Helper()
	h, err := host.Open(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stop(t, h) })
	return h
}

func stop(t *testing.T, h *host.Host) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func code(t *testing.T, err error, want string) {
	t.Helper()
	var e *fons.Error
	if !errors.As(err, &e) || e.Code != want || len(e.RequestID) != 32 || e.Retry == "" {
		t.Fatalf("want %s, got %v", want, err)
	}
}

func raw(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func insert(id, text string) entry { return entry{id, "0", &text} }
func write(ctx context.Context, h *host.Host, name string, data json.RawMessage) (fons.Result, error) {
	op, err := h.NewOperation(ctx, name, data)
	if err != nil {
		return fons.Result{}, err
	}
	return h.Invoke(ctx, name, op, data)
}

func TestIndependentHosts(t *testing.T) {
	a, _, left := settings(t, "left")
	b, _, right := settings(t, "right")
	var order []string
	var mu sync.Mutex
	mark := func(action string) { mu.Lock(); order = append(order, action); mu.Unlock() }
	for i := range a.Modules {
		m := &a.Modules[i]
		m.Start = func(_ context.Context, s fons.Scope) error {
			mark("start." + m.ID)
			return s.OnClose("fixture", func(context.Context) error { mark("close." + m.ID); return nil })
		}
	}
	h, g := open(t, a), open(t, b)
	for _, v := range []struct {
		h    *host.Host
		ctx  context.Context
		text string
	}{{h, left, "one"}, {g, right, "two"}} {
		if _, err := write(v.ctx, v.h, put, raw(insert("same", v.text))); err != nil {
			t.Fatal(err)
		}
	}
	id := raw(target{"same"})
	_, err := g.Query(left, get, id)
	code(t, err, "UNAUTHENTICATED")
	stop(t, h)
	_, err = h.Query(left, get, id)
	code(t, err, "NOT_READY")
	if string(raw(order)) != `["start.catalog","start.notes","close.notes","close.catalog"]` {
		t.Fatal(order)
	}
	var current record
	other, err := g.Query(right, get, id)
	if err != nil || host.Decode(other, &current) != nil || current != (record{"same", "TWO", 1}) {
		t.Fatal(err, string(other))
	}
	a.Create = false
	recovered := open(t, a)
	first, err := recovered.Query(left, get, id)
	if err != nil || host.Decode(first, &current) != nil || current != (record{"same", "ONE", 1}) {
		t.Fatal(err, string(first))
	}
}

func TestIndependentIngress(t *testing.T) {
	c, p, ctx := settings(t, "access")
	cmd := &c.Modules[0].Commands[0]
	plan := cmd.Plan
	entered, release := make(chan struct{}), make(chan struct{})
	cmd.Plan = func(ctx context.Context, in fons.Input, lookup fons.Lookup) (any, error) {
		var v target
		if err := host.Decode(in.Target, &v); err != nil {
			return nil, err
		}
		switch v.ID {
		case "deadline":
			<-ctx.Done()
			return nil, ctx.Err()
		case "revoked":
			close(entered)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-release:
			}
		}
		return plan(ctx, in, lookup)
	}
	h := open(t, c)
	client := func(r request) response { return handle(t.Context(), h, raw(r)) }
	data := raw(insert("private", "confidential"))
	saved, err := write(ctx, h, put, data)
	if err != nil {
		t.Fatal(err)
	}
	result := request{Action: "result", Name: put, Token: p.reader, Data: raw(target{"private"}), Operation: saved.OperationID}
	deny := func(r request, want string) {
		t.Helper()
		v := client(r)
		if v.Value != nil || v.Error == nil {
			t.Fatal("unexpected disclosure")
		}
		code(t, v.Error, want)
	}
	deny(result, "FORBIDDEN")
	deny(request{Action: "invoke", Name: put, Token: p.reader, Data: data, Operation: saved.OperationID}, "FORBIDDEN")
	deny(request{Action: "query", Name: get, Token: "bad", Data: result.Data}, "UNAUTHENTICATED")
	if r := handle(ctx, h, []byte(`{"action":"query","role":"editor"}`)); r.Error == nil || r.Error.Code != "INVALID_ARGUMENT" {
		t.Fatal("accepted untrusted role")
	}
	cmdFor := func(id string) request {
		d := raw(insert(id, "no effect"))
		op, err := h.NewOperation(ctx, put, d)
		if err != nil {
			t.Fatal(err)
		}
		return request{Action: "invoke", Name: put, Token: p.editor, Operation: op, Data: d}
	}
	late := cmdFor("deadline")
	late.Timeout = 50
	deny(late, "DEADLINE_EXCEEDED")
	aborted, cancel := context.WithCancel(ctx)
	cancel()
	if v := handle(aborted, h, raw(late)); v.Error == nil || v.Error.Reason != "request.canceled" {
		t.Fatal("cancellation lost")
	}
	before := cmdFor("revoked")
	done := make(chan response, 1)
	go func() { done <- client(before) }()
	select {
	case <-entered:
	case <-time.After(4 * time.Second):
		t.Fatal("planner did not enter")
	}
	err = h.ChangeAccess(t.Context(), func() { p.revoked.Store(true) })
	close(release)
	reply := <-done
	if err != nil || reply.Value != nil || reply.Error == nil {
		t.Fatal("revoked commit", err)
	}
	code(t, reply.Error, "UNAUTHENTICATED")
	result.Token = p.editor
	deny(result, "UNAUTHENTICATED")
	deny(request{Action: "invoke", Name: put, Token: p.editor, Data: data, Operation: saved.OperationID}, "UNAUTHENTICATED")
	if err = h.ChangeAccess(t.Context(), func() { p.revoked.Store(false); p.expires = time.Now().Add(-time.Second) }); err != nil {
		t.Fatal(err)
	}
	deny(result, "UNAUTHENTICATED")
	deny(before, "UNAUTHENTICATED")
}

func TestIndependentBatch(t *testing.T) {
	c, _, ctx := settings(t, "batch")
	b := &c.Modules[0].Commands[1].Repository
	apply := b.Apply
	var borrowed fons.Writer
	b.Apply = func(ctx context.Context, w fons.Writer, change fons.Change) (json.RawMessage, error) {
		borrowed = w
		return apply(ctx, w, change)
	}
	h := open(t, c)
	first := insert("fresh", "one")
	// A stale middle item must undo valid rows on both sides, even if
	// the statement was able to insert them. Preserve the supplied order.
	middle := insert("absent", "two")
	middle.Expected = "1"
	last := insert("last <&>三", " three ")
	data := raw(entries{Items: []entry{first, middle, last}})
	id := raw(targets{[]string{first.ID, middle.ID, last.ID}})
	_, err := h.NewOperation(ctx, batch, raw(entries{Items: []entry{first, last, first}}))
	code(t, err, "INVALID_ARGUMENT")
	op, err := h.NewOperation(ctx, batch, data)
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.Invoke(ctx, batch, op, data)
	code(t, err, "CONFLICT")
	if _, err = borrowed.Exec("DELETE FROM notebook_entries"); err == nil {
		t.Fatal("escaped repository")
	}
	_, err = h.Result(ctx, batch, op, id)
	code(t, err, "NOT_FOUND")
	var rows []record
	v, err := h.Query(ctx, "notes.list", id)
	if err != nil || host.Decode(v, &rows) != nil || !slices.Equal(rows, []record{{ID: first.ID}, {ID: middle.ID}, {ID: last.ID}}) {
		t.Fatal("partial write", err, string(v))
	}
	if _, err = write(ctx, h, put, raw(insert("absent", "prior"))); err != nil {
		t.Fatal(err)
	}
	want := string(raw([]record{{"fresh", "ONE", 1}, {"absent", "TWO", 2}, {last.ID, "THREE", 1}}))
	for range 2 {
		got, err := h.Invoke(ctx, batch, op, data)
		if err != nil || string(got.Value) != want {
			t.Fatal("same ID", err, string(got.Value))
		}
	}
	mutated := raw(entries{Items: []entry{insert("fresh", "other"), middle, last}})
	_, err = h.Invoke(ctx, batch, op, mutated)
	code(t, err, "CONFLICT")
	stop(t, h)
	c.Create = false
	h = open(t, c)
	confirmed, err := h.Result(ctx, batch, op, id)
	if err != nil || string(confirmed.Value) != want {
		t.Fatal(err)
	}
}

func TestIndependentPressure(t *testing.T) {
	c, _, ctx := settings(t, "pressure")
	cmd := &c.Modules[0].Commands[0]
	original := cmd.Plan
	const count = 32
	entered, release := make(chan struct{}, count), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	cmd.Plan = func(ctx context.Context, in fons.Input, lookup fons.Lookup) (any, error) {
		entered <- struct{}{}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-release:
		}
		return original(ctx, in, lookup)
	}
	h := open(t, c)
	done := make(chan error, count)
	for i := range count {
		go func() {
			_, err := write(ctx, h, put, raw(insert(fmt.Sprintf("held-%02d", i), "held")))
			done <- err
		}()
	}
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for range count {
		select {
		case <-entered:
		case err := <-done:
			t.Fatal("exited before saturation", err)
		case <-timer.C:
			t.Fatal("did not fill")
		}
	}
	before := time.Now()
	_, err := h.Query(ctx, get, raw(target{"overflow"}))
	elapsed := time.Since(before)
	code(t, err, "RESOURCE_EXHAUSTED")
	if elapsed >= time.Second {
		t.Fatal("overload waited", elapsed)
	}
	if err = h.ChangeAccess(ctx, func() {}); err != nil {
		t.Fatal("no control admission", err)
	}
	unblock()
	for range count {
		if err = <-done; err != nil {
			t.Fatal(err)
		}
	}
	if _, err = write(ctx, h, put, raw(insert("resumed", "ok"))); err != nil {
		t.Fatal(err)
	}
	t.Logf("held=%d rejected=1 rejection_us=%d resumed=1", count, elapsed.Microseconds())
}
