package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/jackc/pgx/v5"
)

type workerConfig struct {
	DSN      string    `json:"dsn"`
	Key      int64     `json:"key"`
	Deadline time.Time `json:"deadline"`
}
type workerCommand struct {
	Action string `json:"action"`
}
type workerEvent struct {
	Type            string `json:"type"`
	Error           string `json:"error,omitempty"`
	At              string `json:"at"`
	ProcessID       int    `json:"process_id"`
	BackendPID      uint32 `json:"backend_pid,omitempty"`
	LockBackendPID  uint32 `json:"lock_backend_pid,omitempty"`
	VisibleFacts    int    `json:"visible_facts,omitempty"`
	VisibleReceipts int    `json:"visible_receipts,omitempty"`
}

type helper struct {
	stdin  io.WriteCloser
	events <-chan workerEvent
	done   <-chan struct{}
	cancel context.CancelFunc
}

func startHelper(ctx context.Context, role, dsn string) (*helper, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	childCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(childCtx, exe, "-worker", role)
	input, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	// Diagnostics are not mixed with the machine protocol. The worker's error
	// event carries a redacted failure; pgx does not print the DSN password.
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	events := make(chan workerEvent, 16)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(events)
		decoder := json.NewDecoder(io.LimitReader(output, 1<<20))
		for {
			var event workerEvent
			if err := decoder.Decode(&event); err != nil {
				if !errors.Is(err, io.EOF) {
					select {
					case events <- workerEvent{Type: "error", Error: "worker protocol: " + err.Error()}:
					case <-childCtx.Done():
					}
				}
				break
			}
			select {
			case events <- event:
			case <-childCtx.Done():
				_ = cmd.Wait()
				return
			}
		}
		if err := cmd.Wait(); err != nil {
			select {
			case events <- workerEvent{Type: "error", Error: "worker exit: " + err.Error()}:
			case <-childCtx.Done():
			}
		}
	}()
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(30 * time.Second)
	}
	if err := json.NewEncoder(input).Encode(workerConfig{DSN: dsn, Key: lockKey, Deadline: deadline}); err != nil {
		input.Close()
		cancel()
		return nil, err
	}
	return &helper{stdin: input, events: events, done: done, cancel: cancel}, nil
}
func (h *helper) stop() {
	_ = h.stdin.Close()
	h.cancel()
	select {
	case <-h.done:
	case <-time.After(3 * time.Second):
	}
}
func (h *helper) send(action string) error {
	return json.NewEncoder(h.stdin).Encode(workerCommand{Action: action})
}
func (h *helper) receive(ctx context.Context, want string) (workerEvent, error) {
	select {
	case event, ok := <-h.events:
		if !ok {
			return event, fmt.Errorf("helper exited before %s", want)
		}
		if event.Type == "error" {
			return event, errors.New(event.Error)
		}
		if event.Type != want {
			return event, fmt.Errorf("expected helper event %s, got %s", want, event.Type)
		}
		return event, nil
	case <-ctx.Done():
		return workerEvent{}, ctx.Err()
	}
}

func workerMain(role string) int {
	decoder := json.NewDecoder(io.LimitReader(os.Stdin, 1<<20))
	var config workerConfig
	if err := decoder.Decode(&config); err != nil {
		_ = json.NewEncoder(os.Stdout).Encode(workerEvent{Type: "error", Error: err.Error()})
		return 1
	}
	ctx, cancel := context.WithDeadline(context.Background(), config.Deadline)
	defer cancel()
	emit := func(event workerEvent) error {
		event.At, event.ProcessID = stamp(), os.Getpid()
		return json.NewEncoder(os.Stdout).Encode(event)
	}
	var err error
	if role == "H1" {
		err = workerH1(ctx, config, decoder, emit)
	} else if role == "H2" {
		err = workerH2(ctx, config, decoder, emit)
	} else {
		err = fmt.Errorf("unknown worker role %q", role)
	}
	if err != nil {
		_ = emit(workerEvent{Type: "error", Error: err.Error()})
		return 1
	}
	return 0
}
func nextCommand(decoder *json.Decoder, want string) error {
	var command workerCommand
	if err := decoder.Decode(&command); err != nil {
		return err
	}
	if command.Action != want {
		return fmt.Errorf("expected command %s, got %s", want, command.Action)
	}
	return nil
}
func workerH1(ctx context.Context, cfg workerConfig, commands *json.Decoder, emit func(workerEvent) error) error {
	holder, err := pgx.Connect(ctx, cfg.DSN)
	if err != nil {
		return err
	}
	defer holder.Close(ctx)
	var acquired bool
	if err := holder.QueryRow(ctx, "select pg_try_advisory_lock($1)", cfg.Key).Scan(&acquired); err != nil {
		return err
	}
	if !acquired {
		return errors.New("H1 could not acquire its private instance lock")
	}
	business, err := pgx.Connect(ctx, cfg.DSN)
	if err != nil {
		return err
	}
	defer business.Close(ctx)
	tx, err := business.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(tx)
	var epoch string
	if err := tx.QueryRow(ctx, "select host_epoch from ownership where slot=$1 for share", slotKey).Scan(&epoch); err != nil {
		return err
	}
	if epoch != epochOld {
		return fmt.Errorf("H1 saw unexpected epoch %q", epoch)
	}
	if _, err := tx.Exec(ctx, "insert into facts(epoch,payload) values($1,'committed-by-old-epoch')", epochOld); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "insert into receipts values('old-commit',$1)", epochOld); err != nil {
		return err
	}
	if err := emit(workerEvent{Type: "old-transaction-ready", BackendPID: business.PgConn().PID(), LockBackendPID: holder.PgConn().PID()}); err != nil {
		return err
	}
	if err := nextCommand(commands, "lose-instance-lock"); err != nil {
		return err
	}
	if err := holder.Close(ctx); err != nil {
		return err
	}
	if err := emit(workerEvent{Type: "instance-lock-lost"}); err != nil {
		return err
	}
	if err := nextCommand(commands, "commit-old"); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	return emit(workerEvent{Type: "old-commit-confirmed"})
}
func workerH2(ctx context.Context, cfg workerConfig, commands *json.Decoder, emit func(workerEvent) error) error {
	holder, err := pgx.Connect(ctx, cfg.DSN)
	if err != nil {
		return err
	}
	defer holder.Close(ctx)
	var acquired bool
	if err := holder.QueryRow(ctx, "select pg_try_advisory_lock($1)", cfg.Key).Scan(&acquired); err != nil {
		return err
	}
	if acquired {
		return errors.New("H2 acquired the instance lock while H1 was holding it")
	}
	if err := emit(workerEvent{Type: "instance-lock-denied", LockBackendPID: holder.PgConn().PID()}); err != nil {
		return err
	}
	if err := nextCommand(commands, "takeover"); err != nil {
		return err
	}
	if _, err := holder.Exec(ctx, "select pg_advisory_lock($1)", cfg.Key); err != nil {
		return err
	}
	business, err := pgx.Connect(ctx, cfg.DSN)
	if err != nil {
		return err
	}
	defer business.Close(ctx)
	tx, err := business.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(tx)
	if err := emit(workerEvent{Type: "takeover-query-started", BackendPID: business.PgConn().PID(), LockBackendPID: holder.PgConn().PID()}); err != nil {
		return err
	}
	var epoch string
	if err := tx.QueryRow(ctx, "select host_epoch from ownership where slot=$1 for update", slotKey).Scan(&epoch); err != nil {
		return err
	}
	if epoch != epochOld {
		return fmt.Errorf("H2 saw unexpected epoch %q", epoch)
	}
	// This read is inside the epoch-changing transaction, after the conflicting
	// lock was granted. It proves H1's fact committed before the new epoch.
	var facts, receipts int
	if err := tx.QueryRow(ctx, "select (select count(*) from facts where epoch=$1),(select count(*) from receipts where epoch=$1)", epochOld).Scan(&facts, &receipts); err != nil {
		return err
	}
	if facts != 1 || receipts != 1 {
		return fmt.Errorf("H1 effects not committed before takeover: facts=%d receipts=%d", facts, receipts)
	}
	if _, err := tx.Exec(ctx, "update ownership set owner_term=owner_term+1,host_epoch=$1 where slot=$2", epochNew, slotKey); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	return emit(workerEvent{Type: "new-epoch-commit-confirmed", VisibleFacts: facts, VisibleReceipts: receipts})
}

type durableSnapshot struct {
	Epoch    string `json:"epoch"`
	Term     string `json:"term"`
	Facts    int    `json:"facts"`
	Receipts int    `json:"receipts"`
}

func snapshotState(ctx context.Context, conn *pgx.Conn) (durableSnapshot, error) {
	var s durableSnapshot
	err := conn.QueryRow(ctx, "select host_epoch,owner_term::text,(select count(*) from facts),(select count(*) from receipts) from ownership where slot=$1", slotKey).Scan(&s.Epoch, &s.Term, &s.Facts, &s.Receipts)
	return s, err
}
func helperHandover(ctx context.Context, dsn string) []step {
	const name = "two-process takeover after loss waits for old transaction"
	failed := func(err error) []step { return []step{{Name: name, Error: err.Error()}} }
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	observer, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return failed(err)
	}
	defer observer.Close(ctx)
	h1, err := startHelper(ctx, "H1", dsn)
	if err != nil {
		return failed(err)
	}
	defer h1.stop()
	ready, err := h1.receive(ctx, "old-transaction-ready")
	if err != nil {
		return failed(err)
	}
	h2, err := startHelper(ctx, "H2", dsn)
	if err != nil {
		return failed(err)
	}
	defer h2.stop()
	denied, err := h2.receive(ctx, "instance-lock-denied")
	if err != nil {
		return failed(err)
	}
	if ready.ProcessID == denied.ProcessID || ready.ProcessID == os.Getpid() || denied.ProcessID == os.Getpid() {
		return failed(errors.New("H1 and H2 are not independent processes"))
	}
	before, err := snapshotState(ctx, observer)
	if err != nil {
		return failed(err)
	}
	if before.Epoch != epochOld || before.Facts != 0 || before.Receipts != 0 {
		return failed(fmt.Errorf("unexpected durable state before handover: %+v", before))
	}
	if err := h1.send("lose-instance-lock"); err != nil {
		return failed(err)
	}
	lost, err := h1.receive(ctx, "instance-lock-lost")
	if err != nil {
		return failed(err)
	}
	if err := h2.send("takeover"); err != nil {
		return failed(err)
	}
	started, err := h2.receive(ctx, "takeover-query-started")
	if err != nil {
		return failed(err)
	}
	graph, err := observeBlocked(ctx, observer, started.BackendPID, ready.BackendPID)
	if err != nil {
		return failed(err)
	}
	waiting, err := snapshotState(ctx, observer)
	if err != nil {
		return failed(err)
	}
	if waiting != before {
		return failed(errors.New("takeover changed committed state while H1 was still inside its barrier"))
	}
	if err := h1.send("commit-old"); err != nil {
		return failed(err)
	}
	oldCommit, err := h1.receive(ctx, "old-commit-confirmed")
	if err != nil {
		return failed(err)
	}
	newCommit, err := h2.receive(ctx, "new-epoch-commit-confirmed")
	if err != nil {
		return failed(err)
	}
	after, err := snapshotState(ctx, observer)
	if err != nil {
		return failed(err)
	}
	ok := after.Epoch == epochNew && after.Facts == 1 && after.Receipts == 1 && newCommit.VisibleFacts == 1 && newCommit.VisibleReceipts == 1
	return []step{{Name: name, OK: ok, Metrics: map[string]any{"h1_process_id": ready.ProcessID, "h2_process_id": denied.ProcessID, "h1_business_pid": ready.BackendPID, "h2_business_pid": started.BackendPID,
		"lock_graph": graph, "before": before, "while_waiting": waiting, "after": after, "old_transaction_ready": ready.At, "instance_lock_lost": lost.At, "old_commit_confirmed": oldCommit.At, "new_epoch_commit_confirmed": newCommit.At,
		"old_facts_visible_in_new_epoch_transaction": newCommit.VisibleFacts, "commit_order_basis": "database lock wait plus committed old fact visible inside H2; not network reply arrival order"}}}
}

func observeBlocked(ctx context.Context, observer *pgx.Conn, waiter, blocker uint32) (json.RawMessage, error) {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var blocked bool
		if err := observer.QueryRow(ctx, "select case when $1::int=0 then cardinality(pg_blocking_pids($2::int))>0 else $1::int=any(pg_blocking_pids($2::int)) end", int32(blocker), int32(waiter)).Scan(&blocked); err != nil {
			return nil, err
		}
		if blocked {
			var graph []byte
			err := observer.QueryRow(ctx, `select coalesce(jsonb_agg(jsonb_build_object('pid',pid,'locktype',locktype,'mode',mode,'granted',granted,'blocking_pids',pg_blocking_pids(pid))),'[]'::jsonb) from pg_locks where pid=any($1::int[])`, []int32{int32(waiter), int32(blocker)}).Scan(&graph)
			return json.RawMessage(graph), err
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("backend %d never observed blocked by %d: %w", waiter, blocker, ctx.Err())
		case <-ticker.C:
		}
	}
}
func rollback(tx pgx.Tx) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = tx.Rollback(ctx)
}
