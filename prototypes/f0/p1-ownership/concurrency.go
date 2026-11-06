package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

type workerResult struct {
	code     string
	err      error
	observed string
	won      bool
}

// Every barrier observes early worker results and the case deadline as well as
// readiness. A failed connection or Begin must never strand the coordinator.
func awaitReady(ctx context.Context, ready <-chan struct{}, results <-chan workerResult, count int) error {
	for i := 0; i < count; i++ {
		select {
		case <-ready:
		case result := <-results:
			if result.err != nil {
				return result.err
			}
			return errors.New("worker finished before reaching readiness barrier")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}
func awaitResult(ctx context.Context, results <-chan workerResult) (workerResult, error) {
	select {
	case result := <-results:
		return result, nil
	case <-ctx.Done():
		return workerResult{}, ctx.Err()
	}
}
func waitRelease(ctx context.Context, release <-chan struct{}) error {
	select {
	case <-release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func failStep(name string, err error) []step { return []step{{Name: name, Error: err.Error()}} }

var errStaleEpoch = errors.New("OWNERSHIP_LOST: stale epoch business write refused")

func guardedBusinessWrite(ctx context.Context, conn *pgx.Conn, epoch, operation string) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(tx)
	var current string
	if err := tx.QueryRow(ctx, "select host_epoch from ownership where slot=$1 for share", slotKey).Scan(&current); err != nil {
		return err
	}
	if current != epoch {
		return errStaleEpoch
	}
	if _, err := tx.Exec(ctx, "insert into facts(epoch,payload) values($1,$2)", epoch, operation); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "insert into receipts values($1,$2)", operation, epoch); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func staleEpochIsRejected(ctx context.Context, dsn string) []step {
	const name = "stale epoch business write rejected without fact or receipt"
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return failStep(name, err)
	}
	defer conn.Close(ctx)
	before, err := snapshotState(ctx, conn)
	if err != nil {
		return failStep(name, err)
	}
	rejected := guardedBusinessWrite(ctx, conn, epochOld, "stale-write")
	if !errors.Is(rejected, errStaleEpoch) {
		return failStep(name, fmt.Errorf("expected stale refusal; got %v", rejected))
	}
	after, err := snapshotState(ctx, conn)
	if err != nil {
		return failStep(name, err)
	}
	if before != after {
		return failStep(name, fmt.Errorf("stale command changed durable state: before=%+v after=%+v", before, after))
	}
	if err := guardedBusinessWrite(ctx, conn, epochNew, "current-epoch-positive-control"); err != nil {
		return failStep(name, err)
	}
	positive, err := snapshotState(ctx, conn)
	if err != nil {
		return failStep(name, err)
	}
	return []step{{Name: name, OK: positive.Facts == after.Facts+1 && positive.Receipts == after.Receipts+1,
		Metrics: map[string]any{"before": before, "after_stale_attempt": after, "after_current_epoch_positive_control": positive, "stale_error": rejected.Error()}}}
}

func serializationConflictIsReported(ctx context.Context, dsn string) []step {
	const name = "serialization conflict surfaces as 40001"
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	a, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return failStep(name, err)
	}
	defer a.Close(ctx)
	b, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return failStep(name, err)
	}
	defer b.Close(ctx)
	observer, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return failStep(name, err)
	}
	defer observer.Close(ctx)
	txA, err := a.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return failStep(name, err)
	}
	defer rollback(txA)
	if _, err := txA.Exec(ctx, "update ownership set owner_term=owner_term+1 where slot=$1", slotKey); err != nil {
		return failStep(name, err)
	}
	ready, results := make(chan struct{}, 1), make(chan workerResult, 1)
	go func() {
		txB, err := b.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
		if err != nil {
			results <- workerResult{err: err}
			return
		}
		defer rollback(txB)
		var term string
		if err := txB.QueryRow(ctx, "select owner_term::text from ownership where slot=$1", slotKey).Scan(&term); err != nil {
			results <- workerResult{err: err}
			return
		}
		ready <- struct{}{}
		_, err = txB.Exec(ctx, "update ownership set owner_term=owner_term+1 where slot=$1", slotKey)
		results <- workerResult{code: sqlState(err), err: err}
	}()
	if err := awaitReady(ctx, ready, results, 1); err != nil {
		return failStep(name, err)
	}
	graph, err := observeBlocked(ctx, observer, b.PgConn().PID(), a.PgConn().PID())
	if err != nil {
		return failStep(name, err)
	}
	if err := txA.Commit(ctx); err != nil {
		return failStep(name, err)
	}
	result, err := awaitResult(ctx, results)
	if err != nil {
		return failStep(name, err)
	}
	return []step{{Name: name, OK: result.code == "40001", Detail: fmt.Sprintf("second writer returned %v", result.err), Metrics: map[string]any{"sqlstate": result.code, "lock_graph": graph}}}
}

func deadlockIsDetected(ctx context.Context, dsn string) []step {
	const name = "deadlock is detected as 40P01"
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ready, results := make(chan struct{}, 2), make(chan workerResult, 2)
	release := make(chan struct{})
	worker := func(first, second string) {
		conn, err := pgx.Connect(ctx, dsn)
		if err != nil {
			results <- workerResult{err: err}
			return
		}
		defer conn.Close(ctx)
		tx, err := conn.Begin(ctx)
		if err != nil {
			results <- workerResult{err: err}
			return
		}
		defer rollback(tx)
		if _, err := tx.Exec(ctx, "update ownership set updated_at=now() where slot=$1", first); err != nil {
			results <- workerResult{err: err}
			return
		}
		ready <- struct{}{}
		if err := waitRelease(ctx, release); err != nil {
			results <- workerResult{err: err}
			return
		}
		_, err = tx.Exec(ctx, "update ownership set updated_at=now() where slot=$1", second)
		results <- workerResult{code: sqlState(err), err: err}
	}
	go worker(slotKey, slotSecond)
	go worker(slotSecond, slotKey)
	if err := awaitReady(ctx, ready, results, 2); err != nil {
		return failStep(name, err)
	}
	close(release)
	deadlocked := 0
	for i := 0; i < 2; i++ {
		result, err := awaitResult(ctx, results)
		if err != nil {
			return failStep(name, err)
		}
		if result.code == "40P01" {
			deadlocked++
		} else if result.err != nil {
			return failStep(name, result.err)
		}
	}
	return []step{{Name: name, OK: deadlocked == 1, Metrics: map[string]any{"deadlocked_transactions": deadlocked, "first_locks_confirmed_before_release": 2}}}
}

func takeoverDisconnection(ctx context.Context, dsn string) []step {
	const name = "takeover connection disconnection fails without effects"
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	holder, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return failStep(name, err)
	}
	defer holder.Close(ctx)
	victim, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return failStep(name, err)
	}
	defer victim.Close(ctx)
	observer, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return failStep(name, err)
	}
	defer observer.Close(ctx)
	before, err := snapshotState(ctx, observer)
	if err != nil {
		return failStep(name, err)
	}
	tx, err := holder.Begin(ctx)
	if err != nil {
		return failStep(name, err)
	}
	defer rollback(tx)
	var epoch string
	if err := tx.QueryRow(ctx, "select host_epoch from ownership where slot=$1 for share", slotKey).Scan(&epoch); err != nil {
		return failStep(name, err)
	}
	results := make(chan workerResult, 1)
	go func() {
		vt, err := victim.Begin(ctx)
		if err != nil {
			results <- workerResult{err: err}
			return
		}
		defer rollback(vt)
		_, err = vt.Exec(ctx, "update ownership set host_epoch='must-not-commit' where slot=$1", slotKey)
		results <- workerResult{code: sqlState(err), err: err}
	}()
	graph, err := observeBlocked(ctx, observer, victim.PgConn().PID(), holder.PgConn().PID())
	if err != nil {
		return failStep(name, err)
	}
	var terminated bool
	if err := observer.QueryRow(ctx, "select pg_terminate_backend($1)", int32(victim.PgConn().PID())).Scan(&terminated); err != nil {
		return failStep(name, err)
	}
	result, err := awaitResult(ctx, results)
	if err != nil {
		return failStep(name, err)
	}
	after, err := snapshotState(ctx, observer)
	if err != nil {
		return failStep(name, err)
	}
	return []step{{Name: name, OK: terminated && result.err != nil && before == after, Detail: fmt.Sprintf("terminated backend returned %v", result.err), Metrics: map[string]any{"sqlstate": result.code, "lock_graph": graph, "before": before, "after": after}}}
}

func simultaneousTakeoversOnlyOneWins(ctx context.Context, dsn string) []step {
	const name = "simultaneous takeovers admit exactly one epoch"
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	gateConn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return failStep(name, err)
	}
	defer gateConn.Close(ctx)
	observer, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return failStep(name, err)
	}
	defer observer.Close(ctx)
	gate, err := gateConn.Begin(ctx)
	if err != nil {
		return failStep(name, err)
	}
	defer rollback(gate)
	var expected string
	if err := gate.QueryRow(ctx, "select host_epoch from ownership where slot=$1 for update", slotKey).Scan(&expected); err != nil {
		return failStep(name, err)
	}
	ready, results, pids := make(chan struct{}, 2), make(chan workerResult, 2), make(chan uint32, 2)
	for i := 0; i < 2; i++ {
		go func() {
			conn, err := pgx.Connect(ctx, dsn)
			if err != nil {
				results <- workerResult{err: err}
				return
			}
			defer conn.Close(ctx)
			tx, err := conn.Begin(ctx)
			if err != nil {
				results <- workerResult{err: err}
				return
			}
			defer rollback(tx)
			pids <- conn.PgConn().PID()
			ready <- struct{}{}
			var epoch string
			if err := tx.QueryRow(ctx, "select host_epoch from ownership where slot=$1 for update", slotKey).Scan(&epoch); err != nil {
				results <- workerResult{err: err}
				return
			}
			if epoch != expected {
				results <- workerResult{observed: epoch}
				return
			}
			_, err = tx.Exec(ctx, "update ownership set host_epoch='epoch-3',owner_term=owner_term+1 where slot=$1", slotKey)
			if err == nil {
				err = tx.Commit(ctx)
			}
			results <- workerResult{observed: epoch, won: err == nil, err: err}
		}()
	}
	if err := awaitReady(ctx, ready, results, 2); err != nil {
		return failStep(name, err)
	}
	var graphs []any
	for i := 0; i < 2; i++ {
		var pid uint32
		select {
		case pid = <-pids:
		case <-ctx.Done():
			return failStep(name, ctx.Err())
		}
		graph, err := observeBlocked(ctx, observer, pid, 0)
		if err != nil {
			return failStep(name, err)
		}
		graphs = append(graphs, graph)
	}
	if err := gate.Commit(ctx); err != nil {
		return failStep(name, err)
	}
	wins := 0
	observed := []string{}
	for i := 0; i < 2; i++ {
		result, err := awaitResult(ctx, results)
		if err != nil {
			return failStep(name, err)
		}
		if result.err != nil {
			return failStep(name, result.err)
		}
		if result.won {
			wins++
		}
		observed = append(observed, result.observed)
	}
	return []step{{Name: name, OK: wins == 1, Metrics: map[string]any{"wins": wins, "refusals": 2 - wins, "observed_epochs": observed, "lock_graphs": graphs, "coordinator_backend_pid": gateConn.PgConn().PID()}}}
}
