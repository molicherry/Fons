//go:build fons_web || fons_data

package sqlite

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"

	"fons.dev/fons/internal/storage"
)

type turnTest struct {
	*WebStore
	ctx     context.Context
	epoch   string
	release func()
	done    <-chan error
}

// Hold one real transaction while queuing a known set of records for the
// next writer. Inspect the queue under its mutex, never infer order from time.
func startTurn(t *testing.T) *turnTest {
	t.Helper()
	s, c, epoch := webWriter(t)
	entered, release := make(chan struct{}), make(chan struct{})
	g := &turnTest{s, RecordCommand(c), epoch, sync.OnceFunc(func() { close(release) }), nil}
	t.Cleanup(g.release)
	g.done = g.call(g.ctx, func(ctx context.Context, tx storage.Tx) error {
		close(entered)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	select {
	case <-entered:
	case err := <-g.done:
		t.Fatal("first writer", err)
	}
	return g
}

func (g *turnTest) call(ctx context.Context, f func(context.Context, storage.Tx) error) <-chan error {
	done := make(chan error, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- fmt.Errorf("panic: %v", r)
			}
		}()
		done <- g.Write(ctx, g.epoch, f)
	}()
	return done
}

func (g *turnTest) add(t *testing.T, ctx context.Context, f func(context.Context, storage.Tx) error) <-chan error {
	t.Helper()
	waiting := func() int {
		g.records.mu.Lock()
		defer g.records.mu.Unlock()
		return len(g.records.waiting)
	}
	n := waiting()
	done := g.call(ctx, f)
	deadline := time.Now().Add(2 * time.Second)
	for waiting() != n+1 {
		select {
		case err := <-done:
			t.Fatal("did not queue", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("waiting for next turn", n)
		}
		runtime.Gosched()
	}
	return done
}

func (g *turnTest) begin(t *testing.T) {
	t.Helper()
	g.release()
	if err := <-g.done; err != nil {
		t.Fatal("blocked writer", err)
	}
}

func writeItem(id int) func(context.Context, storage.Tx) error {
	return func(c context.Context, tx storage.Tx) error {
		_, err := tx.Exec(c, insertItem, id, fmt.Sprint(id))
		return err
	}
}

func TestPreparedWriterGroup(t *testing.T) {
	g := startTurn(t)
	queued, drop := context.WithCancel(g.ctx)
	removed := g.add(t, queued, writeItem(10))
	drop()
	if err := <-removed; !errors.Is(err, context.Canceled) {
		t.Fatal("queue cancellation", err)
	}
	var escaped storage.Tx
	first := g.add(t, g.ctx, func(c context.Context, tx storage.Tx) error {
		escaped = tx
		if err := g.Write(c, g.epoch, writeItem(11)); !errors.Is(err, storage.ErrNestedTransaction) {
			return fmt.Errorf("nested: %v", err)
		}
		return writeItem(1)(c, tx)
	})
	conflict := g.add(t, g.ctx, writeItem(1))
	sentinel := errors.New("rollback second insert")
	aborted := g.add(t, g.ctx, func(c context.Context, tx storage.Tx) error {
		if err := writeItem(2)(c, tx); err != nil {
			return err
		}
		return sentinel
	})
	cancelCtx, cancel := context.WithCancel(g.ctx)
	defer cancel()
	cancelled := g.add(t, cancelCtx, func(c context.Context, tx storage.Tx) error {
		if err := writeItem(3)(c, tx); err != nil {
			return err
		}
		cancel()
		return nil
	})
	panicked := g.add(t, g.ctx, func(c context.Context, tx storage.Tx) error {
		if err := writeItem(4)(c, tx); err != nil {
			return err
		}
		panic("owner")
	})
	entered, finish := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(finish) })
	defer release()
	last := g.add(t, g.ctx, func(c context.Context, tx storage.Tx) error {
		if err := writeItem(5)(c, escaped); !errors.Is(err, storage.ErrTransactionClosed) {
			return fmt.Errorf("escaped scope: %v", err)
		}
		var n int
		if err := tx.QueryRow(c, "SELECT count(*) FROM item").Scan(&n); err != nil || n != 1 {
			return fmt.Errorf("savepoints %d: %v", n, err)
		}
		close(entered)
		select {
		case <-finish:
		case <-c.Done():
			return c.Err()
		}
		return writeItem(6)(c, tx)
	})
	g.begin(t)
	select {
	case <-entered:
	case err := <-last:
		t.Fatal("missing last callback", err)
	}
	select {
	case err := <-first:
		t.Fatal("reply before COMMIT", err)
	default:
	}
	if count(t, g.readers, "SELECT count(*) FROM item") != 0 {
		t.Fatal("uncommitted row visible")
	}
	release()
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err := <-conflict; err == nil {
		t.Fatal("duplicate insert")
	}
	if err := <-aborted; !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	if err := <-cancelled; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := <-panicked; err == nil || err.Error() != "panic: owner" {
		t.Fatal("panic not returned to owner", err)
	}
	if err := <-last; err != nil {
		t.Fatal(err)
	}
	if count(t, g.readers, "SELECT count(*) FROM item") != 2 || count(t, g.readers, "SELECT count(*) FROM item WHERE id IN (1,6)") != 2 {
		t.Fatal("rollback leaked across records")
	}
}

func TestPreparedWriterGroupAbort(t *testing.T) {
	g := startTurn(t)
	first := g.add(t, g.ctx, writeItem(1))
	aborted := g.add(t, g.ctx, func(c context.Context, tx storage.Tx) error {
		_, err := tx.Exec(c, "INSERT OR ROLLBACK INTO item VALUES(1,'duplicate')")
		return err
	})
	last := g.add(t, g.ctx, writeItem(2))
	g.begin(t)
	for _, done := range []<-chan error{first, aborted, last} {
		if err := <-done; err == nil {
			t.Fatal("ack after transaction lost")
		}
	}
	if count(t, g.readers, "SELECT count(*) FROM item") != 0 {
		t.Fatal("autocommit after lost transaction")
	}
	if err := g.Write(g.ctx, g.epoch, writeItem(3)); err != nil {
		t.Fatal("retry after rollback", err)
	}
}

func TestPreparedWriterGroupUnknown(t *testing.T) {
	g := startTurn(t)
	replies := []<-chan error{g.add(t, g.ctx, writeItem(1))}
	replies = append(replies, g.add(t, g.ctx, func(c context.Context, tx storage.Tx) error {
		// Deferred constraint failure reaches the adapter's unknown-COMMIT path.
		_, err := tx.Exec(c, "INSERT INTO ref VALUES(999)")
		return err
	}))
	for i := 2; i <= maxRecordsPerCommit; i++ {
		replies = append(replies, g.add(t, g.ctx, writeItem(i)))
	}
	g.begin(t)
	for _, done := range replies {
		if err := <-done; !errors.Is(err, storage.ErrCommitUnknown) {
			t.Fatal("group outcome", err)
		}
	}
	if err := g.Write(g.ctx, g.epoch, writeItem(17)); !errors.Is(err, storage.ErrCommitUnknown) {
		t.Fatal("accepted after commit failure", err)
	}
	if count(t, g.readers, "SELECT count(*) FROM item") != 0 {
		t.Fatal("escaped transaction after unknown commit")
	}
}
