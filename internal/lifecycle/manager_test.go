package lifecycle

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testModule struct {
	register func(Registrar) error
	start    func(context.Context, Runtime) error
	stop     func(context.Context) error
}

func (m *testModule) Register(r Registrar) error {
	if m.register != nil {
		return m.register(r)
	}
	return nil
}
func (m *testModule) Start(ctx context.Context, r Runtime) error {
	if m.start != nil {
		return m.start(ctx, r)
	}
	return nil
}
func (m *testModule) Stop(ctx context.Context) error {
	if m.stop != nil {
		return m.stop(ctx)
	}
	return nil
}
func declared(services []ServiceDeclaration, deps []Dependency) *testModule {
	return &testModule{register: func(r Registrar) error {
		for _, s := range services {
			if err := r.Service(s); err != nil {
				return err
			}
		}
		for _, d := range deps {
			if err := r.Dependency(d); err != nil {
				return err
			}
		}
		return nil
	}}
}
func service(id string) []ServiceDeclaration { return []ServiceDeclaration{{ID: id, Version: "1.0.0"}} }
func needs(id string) []Dependency           { return []Dependency{{ServiceID: id, Version: "1.0.0"}} }
func state(m *Manager, id string) Observation {
	for _, s := range m.Snapshot() {
		if s.ModuleID == id {
			return s
		}
	}
	return Observation{}
}
func manager(t *testing.T, defs ...Definition) *Manager {
	t.Helper()
	m, err := New(defs)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestDeclarationsRejectInvalidGraphsBeforeAnyStart(t *testing.T) {
	for _, tt := range []struct {
		name, diagnostic string
		defs             []Definition
	}{
		{"cycle", "cycle", []Definition{{ID: "a", Module: declared(service("a"), needs("b"))}, {ID: "b", Module: declared(service("b"), needs("a"))}}},
		{"duplicate provider", "duplicate service", []Definition{{ID: "a", Module: declared(service("s"), nil)}, {ID: "b", Module: declared(service("s"), nil)}}},
		{"required absent", "missing service", []Definition{{ID: "a", Module: declared(nil, needs("absent"))}}},
		{"incompatible version", "UNSUPPORTED_VERSION", []Definition{{ID: "a", Module: declared(service("s"), nil)}, {ID: "b", Module: declared(nil, []Dependency{{ServiceID: "s", Version: "2.0.0"}})}}},
		{"undeclared degradation", "optional degradation", []Definition{{ID: "a", Module: declared(nil, []Dependency{{ServiceID: "s", Version: "1.0.0", Optional: true}})}}},
		{"duplicate module", "duplicate module", []Definition{{ID: "a", Module: &testModule{}}, {ID: "a", Module: &testModule{}}}},
		{"ignored bad declaration", "requires ID", []Definition{{ID: "a", Module: &testModule{register: func(r Registrar) error { _ = r.Service(ServiceDeclaration{}); return nil }}}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var starts atomic.Int32
			for _, d := range tt.defs {
				d.Module.(*testModule).start = func(context.Context, Runtime) error { starts.Add(1); return nil }
			}
			if _, err := New(tt.defs); err == nil || !strings.Contains(err.Error(), tt.diagnostic) {
				t.Fatalf("error=%v, want %q", err, tt.diagnostic)
			}
			if starts.Load() != 0 {
				t.Fatal("invalid graph started a module")
			}
		})
	}
}

func TestStableTopologicalLayersAndReverseStop(t *testing.T) {
	var events []string
	defs := []Definition{{ID: "a", Module: declared(service("a"), needs("z"))}, {ID: "z", Module: declared(service("z"), nil)}, {ID: "b", Module: declared(service("b"), nil)}}
	for _, d := range defs {
		id := d.ID
		mod := d.Module.(*testModule)
		mod.start = func(context.Context, Runtime) error { events = append(events, "start-"+id); return nil }
		mod.stop = func(context.Context) error { events = append(events, "stop-"+id); return nil }
	}
	m := manager(t, defs...)
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := m.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if want := []string{"start-b", "start-z", "start-a", "stop-a", "stop-z", "stop-b"}; !reflect.DeepEqual(events, want) {
		t.Fatalf("events=%v want=%v", events, want)
	}
}

func TestOptionalAbsenceIsExplicitDegradation(t *testing.T) {
	mod := declared(nil, []Dependency{{ServiceID: "optional", Version: "1.0.0", Optional: true, Degradation: "read-only"}})
	mod.start = func(_ context.Context, r Runtime) error {
		if got := r.MissingOptional(); !reflect.DeepEqual(got, []string{"optional"}) {
			t.Errorf("missing=%v", got)
		}
		return nil
	}
	m := manager(t, Definition{ID: "optional-user", Required: true, Module: mod})
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := state(m, "optional-user").State; got != "ready" {
		t.Fatal(got)
	}
	if err := m.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestPartialStartupCleansOnceAndBlocksDependentsOnly(t *testing.T) {
	var closed, exited, dependentStarts atomic.Int32
	bad := declared(service("bad"), nil)
	bad.start = func(_ context.Context, r Runtime) error {
		if err := r.Scope().OnClose("handle", func(context.Context) error { closed.Add(1); return nil }); err != nil {
			return err
		}
		if err := r.Scope().Go("timer", func(ctx context.Context) error { <-ctx.Done(); exited.Add(1); return ctx.Err() }); err != nil {
			return err
		}
		return errors.New("injected partial startup failure")
	}
	dependent := declared(nil, needs("bad"))
	dependent.start = func(context.Context, Runtime) error { dependentStarts.Add(1); return nil }
	m := manager(t, Definition{ID: "bad", Module: bad}, Definition{ID: "dependent", Required: true, Module: dependent}, Definition{ID: "independent", Required: true, Module: &testModule{}})
	if err := m.Start(context.Background()); !errors.Is(err, ErrDependencyBlocked) {
		t.Fatalf("start=%v", err)
	}
	if closed.Load() != 1 || exited.Load() != 1 || dependentStarts.Load() != 0 {
		t.Fatalf("closed=%d exited=%d dependentStarts=%d", closed.Load(), exited.Load(), dependentStarts.Load())
	}
	if state(m, "bad").State != "failed" || state(m, "dependent").State != "blocked" || state(m, "independent").State != "ready" {
		t.Fatalf("snapshot=%+v", m.Snapshot())
	}
	for range 2 {
		if err := m.Stop(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if closed.Load() != 1 {
		t.Fatal("cleanup repeated")
	}
}

func TestDisableValidatesImpactBeforeMutationAndNewGenerationOnEnable(t *testing.T) {
	base := declared(service("base"), nil)
	dependent := declared(nil, needs("base"))
	m := manager(t, Definition{ID: "base", Required: true, Module: base}, Definition{ID: "dependent", Required: true, Module: dependent})
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	old := state(m, "base").Generation
	if err := m.Disable(context.Background(), "base", false); !errors.Is(err, ErrDependencyBlocked) {
		t.Fatal(err)
	}
	if !state(m, "base").Desired || state(m, "base").State != "ready" {
		t.Fatal("rejected disable changed live selection")
	}
	if err := m.Disable(context.Background(), "base", true); err != nil {
		t.Fatal(err)
	}
	for _, s := range m.Snapshot() {
		if s.Desired || s.State != "stopped" {
			t.Fatalf("cascade=%+v", s)
		}
	}
	if err := m.Enable(context.Background(), "base"); err != nil {
		t.Fatal(err)
	}
	if newGeneration := state(m, "base").Generation; newGeneration == old || newGeneration == "" {
		t.Fatal("generation was reused")
	}
	if err := m.Enable(context.Background(), "dependent"); err != nil {
		t.Fatal(err)
	}
	if err := m.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestStopTimeoutPreservesProviderUntilDependentActuallyExits(t *testing.T) {
	var providerStops, providerCloses, dependentCloses atomic.Int32
	stopEntered, allowStop := make(chan struct{}), make(chan struct{})
	base := declared(service("base"), nil)
	base.start = func(_ context.Context, r Runtime) error {
		return r.Scope().OnClose("pool", func(context.Context) error { providerCloses.Add(1); return nil })
	}
	base.stop = func(context.Context) error { providerStops.Add(1); return nil }
	dependent := declared(nil, needs("base"))
	dependent.start = func(_ context.Context, r Runtime) error {
		return r.Scope().OnClose("dependent-handle", func(context.Context) error { dependentCloses.Add(1); return nil })
	}
	dependent.stop = func(context.Context) error { close(stopEntered); <-allowStop; return nil }
	m := manager(t, Definition{ID: "base", Module: base}, Definition{ID: "dependent", Module: dependent})
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- m.Stop(ctx) }()
	<-stopEntered
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("stop=%v", err)
	}
	if providerStops.Load() != 0 || providerCloses.Load() != 0 || dependentCloses.Load() != 0 {
		t.Fatal("resources closed while dependent Stop still running")
	}
	if state(m, "base").State != "needs-restart" || state(m, "dependent").State != "needs-restart" {
		t.Fatalf("snapshot=%+v", m.Snapshot())
	}
	if err := m.Enable(context.Background(), "dependent"); !errors.Is(err, ErrNeedsRestart) {
		t.Fatalf("readmitted=%v", err)
	}
	close(allowStop)
	if err := m.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if providerStops.Load() != 1 || providerCloses.Load() != 1 || dependentCloses.Load() != 1 {
		t.Fatal("cleanup did not eventually complete exactly once")
	}
}

func TestStartupTimeoutCannotReadmitLateReadyInstance(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var closes atomic.Int32
	mod := &testModule{start: func(_ context.Context, r Runtime) error {
		if err := r.Scope().OnClose("resource", func(context.Context) error { closes.Add(1); return nil }); err != nil {
			return err
		}
		close(entered)
		<-release
		return nil
	}}
	m := manager(t, Definition{ID: "hung", Required: true, Module: mod})
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- m.Start(ctx) }()
	<-entered
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if state(m, "hung").State != "needs-restart" || closes.Load() != 0 {
		t.Fatal("timed-out Start was treated as reclaimed")
	}
	if err := m.Start(context.Background()); !errors.Is(err, ErrNeedsRestart) {
		t.Fatalf("late Start readmitted: %v", err)
	}
	close(release)
	if err := m.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if closes.Load() != 1 {
		t.Fatal("late Start resources leaked")
	}
}

func TestLifecycleQueueRespectsCallerDeadline(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	mod := &testModule{start: func(context.Context, Runtime) error { close(entered); <-release; return nil }}
	m := manager(t, Definition{ID: "module", Module: mod})
	started := make(chan error, 1)
	go func() { started <- m.Start(context.Background()) }()
	<-entered
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := m.Stop(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	close(release)
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	if err := m.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotDuringLifecycleChanges(t *testing.T) {
	m := manager(t, Definition{ID: "module", Module: &testModule{}})
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var readers sync.WaitGroup
	readers.Add(1)
	go func() {
		defer readers.Done()
		for {
			select {
			case <-done:
				return
			default:
				if got := m.Snapshot(); len(got) != 1 {
					panic("lost module observation")
				}
			}
		}
	}()
	for range 20 {
		if err := m.Disable(context.Background(), "module", false); err != nil {
			t.Fatal(err)
		}
		if err := m.Enable(context.Background(), "module"); err != nil {
			t.Fatal(err)
		}
	}
	close(done)
	readers.Wait()
	if err := m.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
}
