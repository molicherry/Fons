package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"fons.dev/fons/internal/storage"
	fons "fons.dev/fons/sdk/go"
)

func checkCode(t *testing.T, err error, code string) {
	t.Helper()
	var e *fons.Error
	if !errors.As(err, &e) || e.Code != code || len(e.RequestID) != 32 || e.Retry == "" {
		t.Fatalf("expected %s, got %v", code, err)
	}
}

func tiny(t *testing.T) Config {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return Config{
		AppID: "fixture", Database: filepath.Join(dir, "store"), SDK: fons.SDK, Revision: 1, Create: true,
		Authenticate: func(context.Context) (fons.Principal, error) { return fons.Principal{Name: "test"}, nil },
		Authorize:    func(context.Context, fons.Principal, fons.Action) error { return nil },
		Modules:      []fons.Module{{ID: "example.one", Version: "1.0.0"}},
	}
}

func TestBeforeOpen(t *testing.T) {
	ctx := t.Context()
	c := tiny(t)
	c.SDK = "go/future"
	_, err := Open(ctx, c)
	checkCode(t, err, "UNSUPPORTED_VERSION")
	c.SDK = fons.SDK
	c.Modules[0].Requires = []fons.Dependency{{ID: "absent", Version: "1.0.0"}}
	_, err = Open(ctx, c)
	checkCode(t, err, "DEPENDENCY_BLOCKED")
	c.Modules[0].Requires = nil
	c.Authorize = nil
	_, err = Open(ctx, c)
	checkCode(t, err, "INVALID_ARGUMENT")
	if _, e := os.Stat(c.Database); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("registration touched storage", e)
	}
}

func TestPartialStartAndDrain(t *testing.T) {
	c := tiny(t)
	var exits atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	c.Modules[0].Start = func(ctx context.Context, s fons.Scope) error {
		if err := s.OnClose("resources", func(context.Context) error { exits.Add(1); return nil }); err != nil {
			return err
		}
		return errors.New("private diagnostic")
	}
	ctx := t.Context()
	_, err := Open(ctx, c)
	checkCode(t, err, "DEPENDENCY_BLOCKED")
	if exits.Load() != 1 {
		t.Fatal("partial generation leaked")
	}
	c.Create = false
	c.Modules[0].Start = func(ctx context.Context, s fons.Scope) error {
		return s.Go("worker", func(c context.Context) error {
			close(started)
			<-c.Done()
			<-release
			exits.Add(1)
			return nil
		})
	}
	h, err := Open(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	wait, cancel := context.WithCancel(ctx)
	cancel()
	checkCode(t, h.Close(wait), "INVALID_ARGUMENT")
	_, err = Open(ctx, c)
	close(release)
	checkCode(t, err, "CONFLICT")
	if err = h.Close(ctx); err != nil || exits.Load() != 2 {
		t.Fatal(err, exits.Load())
	}
	if err = h.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

type unknown struct {
	storage.Database
	writes atomic.Int32
}

func (d *unknown) Write(context.Context, string, func(context.Context, storage.Tx) error) error {
	d.writes.Add(1)
	return storage.ErrCommitUnknown
}

func TestSharedUncertainCommit(t *testing.T) {
	ctx := t.Context()
	sink := new(unknown)
	d := orderedDB{Database: sink, write: make(chan struct{}, 1)}
	if err := d.Write(ctx, "a", nil); !errors.Is(err, storage.ErrCommitUnknown) {
		t.Fatal(err)
	}
	checkCode(t, public(d.Read(ctx, nil), ""), "OWNERSHIP_LOST")
	checkCode(t, public(d.Write(ctx, "a", nil), ""), "OWNERSHIP_LOST")
	if sink.writes.Load() != 1 {
		t.Fatal("admitted peer")
	}
}

func TestDrainRetainedProvider(t *testing.T) {
	c := tiny(t)
	stalled, release := make(chan struct{}), make(chan struct{})
	var stops atomic.Int32
	c.Modules[0].Start = func(_ context.Context, s fons.Scope) error {
		return s.OnClose("slow", func(context.Context) error {
			close(stalled)
			<-release
			return nil
		})
	}
	c.Modules = append(c.Modules, fons.Module{ID: "example.child", Version: "1.0.0", Requires: []fons.Dependency{{ID: "example.one", Version: "1.0.0"}}, Stop: func(context.Context) error {
		stops.Add(1)
		return errors.New("private")
	}})
	ctx := t.Context()
	h, err := Open(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- h.Close(ctx) }()
	select {
	case <-stalled:
	case <-done:
		t.Fatal("released without cleaning provider")
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	c.Create = false
	_, err = Open(ctx, c)
	close(release)
	checkCode(t, err, "CONFLICT")
	checkCode(t, <-done, "INTERNAL")
	if stops.Load() != 1 {
		t.Fatal("repeated Stop")
	}
	c.Modules[0].Start = nil
	c.Modules[1].Stop = nil
	next, err := Open(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if err = next.Close(ctx); err != nil {
		t.Fatal(err)
	}
}
