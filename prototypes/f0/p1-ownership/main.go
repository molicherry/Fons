// Command p1-ownership exercises the PostgreSQL ownership and epoch protocol
// against a real server, including lock-holder disconnection and serialization
// conflicts.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	slotKey    = "fons.f0.prototype"
	lockKey    = 8421
	epochOld   = "epoch-1"
	epochNew   = "epoch-2"
	lineage    = "lineage-1"
	defaultDSN = "postgres://postgres:f0proto@127.0.0.1:55432/fons?sslmode=disable"
)

type step struct {
	Name    string         `json:"name"`
	OK      bool           `json:"ok"`
	Detail  string         `json:"detail,omitempty"`
	Metrics map[string]any `json:"metrics,omitempty"`
	Error   string         `json:"error,omitempty"`
}

type report struct {
	Experiment  string         `json:"experiment"`
	StartedAt   string         `json:"started_at"`
	FinishedAt  string         `json:"finished_at"`
	Environment map[string]any `json:"environment"`
	Steps       []step         `json:"steps"`
	Verdict     string         `json:"verdict"`
}

func main() {
	dsn := flag.String("dsn", defaultDSN, "PostgreSQL DSN")
	out := flag.String("out", "evidence/p1-ownership.json", "evidence output path")
	flag.Parse()

	ctx := context.Background()
	rep := report{
		Experiment: "P1 PostgreSQL ownership, instance lock, epoch ordering and conflict handling",
		StartedAt:  time.Now().UTC().Format(time.RFC3339Nano),
		Environment: map[string]any{
			"go_version": runtime.Version(),
			"go_os":      runtime.GOOS,
			"go_arch":    runtime.GOARCH,
			"dsn_host":   "127.0.0.1:55432",
		},
	}

	admin, err := pgx.Connect(ctx, *dsn)
	if err != nil {
		fail(rep, *out, "connect", err)
	}
	defer admin.Close(ctx)

	var version string
	if err := admin.QueryRow(ctx, "select version()").Scan(&version); err != nil {
		fail(rep, *out, "server_version", err)
	}
	rep.Environment["postgres_version"] = version

	if err := setup(ctx, admin); err != nil {
		fail(rep, *out, "setup", err)
	}
	rep.Steps = append(rep.Steps, step{Name: "schema and ownership row initialized", OK: true})

	rep.Steps = append(rep.Steps, lockHandoverWithInFlightTransaction(ctx, *dsn)...)
	rep.Steps = append(rep.Steps, staleEpochIsRejected(ctx, *dsn)...)
	rep.Steps = append(rep.Steps, takeoverRespectsLockTimeout(ctx, *dsn)...)
	rep.Steps = append(rep.Steps, statementTimeoutIsClassified(ctx, *dsn)...)
	rep.Steps = append(rep.Steps, deadlockIsDetected(ctx, *dsn)...)
	rep.Steps = append(rep.Steps, serializationConflictIsReported(ctx, *dsn)...)
	rep.Steps = append(rep.Steps, simultaneousTakeoversOnlyOneWins(ctx, *dsn)...)
	rep.Steps = append(rep.Steps, committedFactsSurviveHandover(ctx, *dsn)...)

	rep.Verdict = "passed"
	for _, s := range rep.Steps {
		if !s.OK {
			rep.Verdict = "failed"
		}
	}
	rep.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err := write(*out, rep); err != nil {
		fmt.Fprintln(os.Stderr, "write evidence:", err)
		os.Exit(1)
	}
	if rep.Verdict != "passed" {
		os.Exit(1)
	}
}

func setup(ctx context.Context, c *pgx.Conn) error {
	statements := []string{
		"drop table if exists facts",
		"drop table if exists ownership",
		`create table ownership (
			slot text primary key,
			owner_lineage text not null,
			owner_term bigint not null check (owner_term > 0),
			host_epoch text not null,
			updated_at timestamptz not null default now()
		)`,
		`create table facts (
			id bigserial primary key,
			epoch text not null,
			payload text not null,
			created_at timestamptz not null default now()
		)`,
	}
	for _, statement := range statements {
		if _, err := c.Exec(ctx, statement); err != nil {
			return fmt.Errorf("%s: %w", statement, err)
		}
	}
	_, err := c.Exec(ctx,
		"insert into ownership(slot, owner_lineage, owner_term, host_epoch) values ($1,$2,1,$3), ($4,$2,1,$3)",
		slotKey, lineage, epochOld, slotSecond)
	return err
}

const slotSecond = "fons.f0.prototype.secondary"

// lockHandoverWithInFlightTransaction reproduces the case the design calls out:
// the instance-lock holder disconnects, a second Host acquires the instance lock,
// but an old business transaction still holds the ownership row. The takeover must
// wait for that transaction; the two mechanisms are not interchangeable.
func lockHandoverWithInFlightTransaction(ctx context.Context, dsn string) []step {
	const name = "takeover after lock-holder loss waits for the in-flight transaction"

	holder, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	competitor, err := pgx.Connect(ctx, dsn)
	if err != nil {
		holder.Close(ctx)
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	defer competitor.Close(ctx)

	// The old transaction takes the ownership row first. Only then does the
	// instance-lock holder disappear, so the takeover must wait on a
	// transaction that was already in flight.
	oldConn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	defer oldConn.Close(ctx)
	oldTx, err := oldConn.Begin(ctx)
	if err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	defer func() { _ = oldTx.Rollback(ctx) }()
	var oldEpoch string
	if err := oldTx.QueryRow(ctx,
		"select host_epoch from ownership where slot=$1 for share", slotKey).Scan(&oldEpoch); err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	if _, err := oldTx.Exec(ctx,
		"insert into facts(epoch,payload) values($1,'committed-by-old-epoch')", oldEpoch); err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}

	var heldByFirst, acquiredBySecond bool
	if err := holder.QueryRow(ctx, "select pg_try_advisory_lock($1)", lockKey).Scan(&heldByFirst); err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	if err := competitor.QueryRow(ctx, "select pg_try_advisory_lock($1)", lockKey).Scan(&acquiredBySecond); err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	holder.Close(ctx)

	var acquiredAfterDisconnect bool
	if err := competitor.QueryRow(ctx, "select pg_try_advisory_lock($1)", lockKey).Scan(&acquiredAfterDisconnect); err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}

	newConn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	defer newConn.Close(ctx)

	type takeoverResult struct {
		blockedFor time.Duration
		committed  time.Time
		err        error
	}
	done := make(chan takeoverResult, 1)
	beginCh := make(chan error, 1)
	lockHeld := make(chan struct{}, 1)
	go func() {
		tx, err := newConn.Begin(ctx)
		if err != nil {
			beginCh <- err
			done <- takeoverResult{err: err}
			return
		}
		beginCh <- nil
		start := time.Now()
		var current string
		if err := tx.QueryRow(ctx,
			"select host_epoch from ownership where slot=$1 for update", slotKey).Scan(&current); err != nil {
			_ = tx.Rollback(ctx)
			done <- takeoverResult{err: err}
			return
		}
		blocked := time.Since(start)
		lockHeld <- struct{}{}
		if _, err := tx.Exec(ctx,
			"update ownership set owner_term = owner_term + 1, host_epoch = $1, updated_at = now() where slot = $2",
			epochNew, slotKey); err != nil {
			_ = tx.Rollback(ctx)
			done <- takeoverResult{err: err}
			return
		}
		if err := tx.Commit(ctx); err != nil {
			done <- takeoverResult{err: err}
			return
		}
		done <- takeoverResult{blockedFor: blocked, committed: time.Now()}
	}()

	// A failed Begin must fail the step instead of waiting forever.
	if err := <-beginCh; err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	select {
	case <-lockHeld:
		return []step{{Name: name, OK: false, Error: "takeover acquired the ownership row while the old transaction still held it"}}
	case <-time.After(200 * time.Millisecond):
	}

	oldCommittedAt := time.Now()
	if err := oldTx.Commit(ctx); err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	select {
	case <-lockHeld:
	case <-time.After(10 * time.Second):
		return []step{{Name: name, OK: false, Error: "takeover did not acquire the row after the old transaction committed"}}
	}


	select {
	case result := <-done:
		if result.err != nil {
			return []step{{Name: name, OK: false, Error: result.err.Error()}}
		}
		ok := heldByFirst && !acquiredBySecond && acquiredAfterDisconnect &&
			result.blockedFor >= 150*time.Millisecond &&
			!result.committed.Before(oldCommittedAt)
		return []step{{
			Name: name,
			OK:   ok,
			Detail: fmt.Sprintf(
				"instance lock: first=%v competitor=%v after-disconnect=%v; takeover blocked %s; new epoch committed %s after the old transaction committed",
				heldByFirst, acquiredBySecond, acquiredAfterDisconnect,
				result.blockedFor.Round(time.Millisecond),
				result.committed.Sub(oldCommittedAt).Round(time.Millisecond)),
			Metrics: map[string]any{
				"lock_held_by_first":          heldByFirst,
				"competitor_before_loss":      acquiredBySecond,
				"competitor_after_loss":       acquiredAfterDisconnect,
				"takeover_blocked_ms":         result.blockedFor.Milliseconds(),
				"commit_delta_vs_old_ms":      result.committed.Sub(oldCommittedAt).Milliseconds(),
			},
		}}
	case <-time.After(15 * time.Second):
		return []step{{Name: name, OK: false, Error: "takeover did not return within 15s"}}
	}
}

func staleEpochIsRejected(ctx context.Context, dsn string) []step {
	const name = "stale epoch rejected by ownership re-check"
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	defer c.Close(ctx)

	tx, err := c.Begin(ctx)
	if err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var current string
	if err := tx.QueryRow(ctx,
		"select host_epoch from ownership where slot=$1 for share", slotKey).Scan(&current); err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	recheckOK := current == epochNew
	staleMatches := current == epochOld
	tag, err := tx.Exec(ctx,
		"update ownership set updated_at = now() where slot=$1 and host_epoch=$2", slotKey, epochOld)
	if err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	ok := recheckOK && !staleMatches && tag.RowsAffected() == 0
	return []step{{
		Name: name, OK: ok,
		Detail: fmt.Sprintf("locked read returned %q; stale comparison matched=%v; conditional update affected %d rows",
			current, staleMatches, tag.RowsAffected()),
		Metrics: map[string]any{"observed_epoch": current, "cas_rows_affected": tag.RowsAffected()},
	}}
}

func takeoverRespectsLockTimeout(ctx context.Context, dsn string) []step {
	const name = "takeover times out without stealing ownership"
	holder, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	defer holder.Close(ctx)
	waiting, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	defer waiting.Close(ctx)

	holderTx, err := holder.Begin(ctx)
	if err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	defer func() { _ = holderTx.Rollback(ctx) }()
	var held string
	if err := holderTx.QueryRow(ctx,
		"select host_epoch from ownership where slot=$1 for share", slotKey).Scan(&held); err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}

	waitTx, err := waiting.Begin(ctx)
	if err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	defer func() { _ = waitTx.Rollback(ctx) }()
	if _, err := waitTx.Exec(ctx, "set local lock_timeout = '300ms'"); err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	var ignored string
	start := time.Now()
	err = waitTx.QueryRow(ctx,
		"select host_epoch from ownership where slot=$1 for update", slotKey).Scan(&ignored)
	elapsed := time.Since(start)

	var pgErr *pgconn.PgError
	timedOut := errors.As(err, &pgErr) && pgErr.Code == "55P03"
	return []step{{
		Name: name, OK: timedOut && elapsed < 5*time.Second,
		Detail:  fmt.Sprintf("takeover returned %v after %s", err, elapsed.Round(time.Millisecond)),
		Metrics: map[string]any{"elapsed_ms": elapsed.Milliseconds(), "sqlstate": sqlState(err)},
	}}
}

// serializationConflictIsReported shows that concurrent SERIALIZABLE writers on
// the ownership row surface a serialization failure instead of silently winning.
func serializationConflictIsReported(ctx context.Context, dsn string) []step {
	const name = "serialization conflict surfaces as 40001"
	a, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	defer a.Close(ctx)
	b, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	defer b.Close(ctx)

	txA, err := a.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	defer func() { _ = txA.Rollback(ctx) }()

	var termA int64
	if err := txA.QueryRow(ctx, "select owner_term from ownership where slot=$1", slotKey).Scan(&termA); err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	if _, err := txA.Exec(ctx, "update ownership set owner_term = owner_term + 1 where slot=$1", slotKey); err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}

	type conflict struct {
		code string
		err  error
	}
	result := make(chan conflict, 1)
	readDone := make(chan struct{})
	go func() {
		txB, err := b.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
		if err != nil {
			result <- conflict{err: err}
			return
		}
		defer func() { _ = txB.Rollback(ctx) }()
		var termB int64
		if err := txB.QueryRow(ctx, "select owner_term from ownership where slot=$1", slotKey).Scan(&termB); err != nil {
			result <- conflict{err: err}
			return
		}
		close(readDone)
		_, err = txB.Exec(ctx, "update ownership set owner_term = owner_term + 1 where slot=$1", slotKey)
		var pgErr *pgconn.PgError
		code := ""
		if errors.As(err, &pgErr) {
			code = pgErr.Code
		}
		result <- conflict{code: code, err: err}
	}()

	<-readDone
	if err := txA.Commit(ctx); err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}

	select {
	case got := <-result:
		ok := got.code == "40001"
		return []step{{
			Name: name, OK: ok,
			Detail: fmt.Sprintf("second writer got sqlstate=%q err=%v", got.code, got.err),
			Metrics: map[string]any{"sqlstate": got.code},
		}}
	case <-time.After(10 * time.Second):
		return []step{{Name: name, OK: false, Error: "conflict probe did not return"}}
	}
}

// statementTimeoutIsClassified checks that a bounded statement fails with the
// documented cancel code rather than looking like an unknown commit.
func statementTimeoutIsClassified(ctx context.Context, dsn string) []step {
	const name = "statement_timeout is classified as 57014"
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	defer c.Close(ctx)
	if _, err := c.Exec(ctx, "set statement_timeout = '200ms'"); err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	start := time.Now()
	_, err = c.Exec(ctx, "select pg_sleep(1)")
	elapsed := time.Since(start)
	var pgErr *pgconn.PgError
	cancelled := errors.As(err, &pgErr) && pgErr.Code == "57014"
	return []step{{
		Name: name, OK: cancelled && elapsed >= 150*time.Millisecond,
		Detail:  fmt.Sprintf("bounded statement returned %v after %s", err, elapsed.Round(time.Millisecond)),
		Metrics: map[string]any{"elapsed_ms": elapsed.Milliseconds(), "sqlstate": sqlState(err)},
	}}
}

// deadlockIsDetected forces two writers to lock the same rows in opposite order.
func deadlockIsDetected(ctx context.Context, dsn string) []step {
	const name = "deadlock is detected as 40P01"
	type outcome struct {
		code string
		err  error
	}
	results := make(chan outcome, 2)
	firstLocked := make(chan struct{})
	secondLocked := make(chan struct{})
	release := make(chan struct{})

	finish := func(tx pgx.Tx, slot string) {
		if _, err := tx.Exec(ctx, "update ownership set updated_at = now() where slot=$1", slot); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) {
				results <- outcome{code: pgErr.Code, err: err}
			} else {
				results <- outcome{err: err}
			}
			return
		}
		results <- outcome{}
	}

	go func() {
		c, err := pgx.Connect(ctx, dsn)
		if err != nil {
			results <- outcome{err: err}
			return
		}
		defer c.Close(ctx)
		tx, err := c.Begin(ctx)
		if err != nil {
			results <- outcome{err: err}
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, "update ownership set updated_at = now() where slot=$1", slotKey); err != nil {
			results <- outcome{err: err}
			return
		}
		close(firstLocked)
		<-secondLocked
		<-release
		finish(tx, slotSecond)
	}()

	go func() {
		c, err := pgx.Connect(ctx, dsn)
		if err != nil {
			results <- outcome{err: err}
			return
		}
		defer c.Close(ctx)
		tx, err := c.Begin(ctx)
		if err != nil {
			results <- outcome{err: err}
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()
		<-firstLocked
		if _, err := tx.Exec(ctx, "update ownership set updated_at = now() where slot=$1", slotSecond); err != nil {
			results <- outcome{err: err}
			return
		}
		close(secondLocked)
		<-release
		finish(tx, slotKey)
	}()

	<-secondLocked
	close(release)

	deadlocked := 0
	var details []string
	for i := 0; i < 2; i++ {
		result := <-results
		if result.code == "40P01" {
			deadlocked++
		}
		if result.err != nil {
			details = append(details, result.err.Error())
		}
	}
	return []step{{
		Name: name, OK: deadlocked == 1,
		Detail:  strings.Join(details, " | "),
		Metrics: map[string]any{"deadlocked_transactions": deadlocked},
	}}
}

// simultaneousTakeoversOnlyOneWins starts two takeovers from the same expected
// epoch. Only the first may commit the new epoch; the second must re-check and
// refuse instead of overwriting it.
func simultaneousTakeoversOnlyOneWins(ctx context.Context, dsn string) []step {
	const name = "simultaneous takeovers admit exactly one epoch"
	const expected = epochNew
	const winner = "epoch-3"

	type outcome struct {
		won      bool
		observed string
		err      error
	}
	results := make(chan outcome, 2)
	start := make(chan struct{})
	for i := 0; i < 2; i++ {
		go func() {
			c, err := pgx.Connect(ctx, dsn)
			if err != nil {
				results <- outcome{err: err}
				return
			}
			defer c.Close(ctx)
			tx, err := c.Begin(ctx)
			if err != nil {
				results <- outcome{err: err}
				return
			}
			defer func() { _ = tx.Rollback(ctx) }()
			<-start
			var current string
			if err := tx.QueryRow(ctx,
				"select host_epoch from ownership where slot=$1 for update", slotKey).Scan(&current); err != nil {
				results <- outcome{err: err}
				return
			}
			if current != expected {
				results <- outcome{won: false, observed: current}
				return
			}
			tag, err := tx.Exec(ctx,
				"update ownership set owner_term = owner_term + 1, host_epoch = $1 where slot=$2 and host_epoch=$3",
				winner, slotKey, expected)
			if err != nil {
				results <- outcome{err: err}
				return
			}
			if err := tx.Commit(ctx); err != nil {
				results <- outcome{err: err}
				return
			}
			results <- outcome{won: tag.RowsAffected() == 1, observed: current}
		}()
	}
	close(start)

	wins, losses := 0, 0
	var observed []string
	for i := 0; i < 2; i++ {
		result := <-results
		if result.err != nil {
			return []step{{Name: name, OK: false, Error: result.err.Error()}}
		}
		if result.won {
			wins++
		} else {
			losses++
		}
		observed = append(observed, result.observed)
	}
	return []step{{
		Name: name, OK: wins == 1 && losses == 1,
		Detail:  fmt.Sprintf("wins=%d losses=%d observed=%v", wins, losses, observed),
		Metrics: map[string]any{"wins": wins, "losses": losses, "winner_epoch": winner},
	}}
}

func committedFactsSurviveHandover(ctx context.Context, dsn string) []step {
	const name = "committed old-epoch facts survive handover"
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	defer c.Close(ctx)
	var oldFacts, newFacts int
	if err := c.QueryRow(ctx, "select count(*) from facts where epoch=$1", epochOld).Scan(&oldFacts); err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	if err := c.QueryRow(ctx, "select count(*) from facts where epoch=$1", epochNew).Scan(&newFacts); err != nil {
		return []step{{Name: name, OK: false, Error: err.Error()}}
	}
	return []step{{
		Name: name, OK: oldFacts == 1 && newFacts == 0,
		Detail:  fmt.Sprintf("rows under %q=%d, rows under %q=%d", epochOld, oldFacts, epochNew, newFacts),
		Metrics: map[string]any{"old_epoch_rows": oldFacts, "new_epoch_rows": newFacts},
	}}
}

func sqlState(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	if err == nil {
		return ""
	}
	return "non-pg error"
}

func fail(rep report, out, name string, err error) {
	rep.Steps = append(rep.Steps, step{Name: name, OK: false, Error: err.Error()})
	rep.Verdict = "failed"
	rep.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if writeErr := write(out, rep); writeErr != nil {
		fmt.Fprintln(os.Stderr, "write evidence:", writeErr)
	}
	os.Exit(1)
}

func write(out string, rep report) error {
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(out, append(data, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("verdict=%s steps=%d evidence=%s\n", rep.Verdict, len(rep.Steps), out)
	for _, s := range rep.Steps {
		status := "PASS"
		if !s.OK {
			status = "FAIL"
		}
		fmt.Printf("[%s] %s — %s%s\n", status, s.Name, s.Detail, s.Error)
	}
	return nil
}
