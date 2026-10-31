// Command p1-ownership exercises the PostgreSQL ownership and epoch protocol
// described in docs/design.zh-CN.md section 4.2 against a real server.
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
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	slotKey   = "fons.f0.prototype"
	lockKey   = 8421
	epochOld  = "epoch-1"
	epochNew  = "epoch-2"
	lineage   = "lineage-1"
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
		Experiment: "P1 PostgreSQL ownership, instance lock and epoch ordering",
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

	rep.Steps = append(rep.Steps, singleHostLock(ctx, *dsn)...)
	rep.Steps = append(rep.Steps, takeoverWaitsForOldTransaction(ctx, *dsn)...)
	rep.Steps = append(rep.Steps, staleEpochIsRejected(ctx, *dsn)...)
	rep.Steps = append(rep.Steps, takeoverRespectsLockTimeout(ctx, *dsn)...)
	rep.Steps = append(rep.Steps, committedFactsSurviveHandover(ctx, *dsn)...)

	rep.Verdict = "passed"
	for _, s := range rep.Steps {
		if !s.OK {
			rep.Verdict = "failed"
		}
	}
	rep.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	write(*out, rep)
	if rep.Verdict != "passed" {
		os.Exit(1)
	}
}

func setup(ctx context.Context, c *pgx.Conn) error {
	stmts := []string{
		`drop table if exists facts`,
		`drop table if exists ownership`,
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
	for _, s := range stmts {
		if _, err := c.Exec(ctx, s); err != nil {
			return fmt.Errorf("%s: %w", s, err)
		}
	}
	_, err := c.Exec(ctx,
		`insert into ownership(slot, owner_lineage, owner_term, host_epoch) values ($1,$2,1,$3)`,
		slotKey, lineage, epochOld)
	return err
}

// singleHostLock checks that a second session cannot acquire the host instance lock.
func singleHostLock(ctx context.Context, dsn string) []step {
	a, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return []step{{Name: "second host denied by instance lock", OK: false, Error: err.Error()}}
	}
	defer a.Close(ctx)
	b, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return []step{{Name: "second host denied by instance lock", OK: false, Error: err.Error()}}
	}
	defer b.Close(ctx)

	var first, second bool
	if err := a.QueryRow(ctx, "select pg_try_advisory_lock($1)", lockKey).Scan(&first); err != nil {
		return []step{{Name: "second host denied by instance lock", OK: false, Error: err.Error()}}
	}
	if err := b.QueryRow(ctx, "select pg_try_advisory_lock($1)", lockKey).Scan(&second); err != nil {
		return []step{{Name: "second host denied by instance lock", OK: false, Error: err.Error()}}
	}
	ok := first && !second
	return []step{{
		Name:   "second host denied by instance lock",
		OK:     ok,
		Detail: fmt.Sprintf("first holding session acquired=%v, competing session acquired=%v", first, second),
		Metrics: map[string]any{
			"lock_key": lockKey,
		},
	}}
}

// takeoverWaitsForOldTransaction starts an old-epoch write transaction, then a new host
// attempts the takeover. The takeover's SELECT ... FOR UPDATE must block until the old
// transaction commits, and the new epoch must be committed only after that.
func takeoverWaitsForOldTransaction(ctx context.Context, dsn string) []step {
	oldConn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return []step{{Name: "takeover waits for in-flight old-epoch transaction", OK: false, Error: err.Error()}}
	}
	defer oldConn.Close(ctx)
	newConn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return []step{{Name: "takeover waits for in-flight old-epoch transaction", OK: false, Error: err.Error()}}
	}
	defer newConn.Close(ctx)

	oldTx, err := oldConn.Begin(ctx)
	if err != nil {
		return []step{{Name: "takeover waits for in-flight old-epoch transaction", OK: false, Error: err.Error()}}
	}
	var seenByOld string
	if err := oldTx.QueryRow(ctx,
		`select host_epoch from ownership where slot=$1 for share`, slotKey).Scan(&seenByOld); err != nil {
		_ = oldTx.Rollback(ctx)
		return []step{{Name: "takeover waits for in-flight old-epoch transaction", OK: false, Error: err.Error()}}
	}
	if _, err := oldTx.Exec(ctx,
		`insert into facts(epoch,payload) values($1,'committed-by-old-epoch')`, seenByOld); err != nil {
		_ = oldTx.Rollback(ctx)
		return []step{{Name: "takeover waits for in-flight old-epoch transaction", OK: false, Error: err.Error()}}
	}
	oldHoldsLock := time.Now()

	type result struct {
		newEpoch   string
		blockedFor time.Duration
		err        error
	}
	done := make(chan result, 1)
	go func() {
		start := time.Now()
		tx, err := newConn.Begin(ctx)
		if err != nil {
			done <- result{err: err}
			return
		}
		var current string
		if err := tx.QueryRow(ctx,
			`select host_epoch from ownership where slot=$1 for update`, slotKey).Scan(&current); err != nil {
			_ = tx.Rollback(ctx)
			done <- result{err: err}
			return
		}
		blocked := time.Since(start)
		if _, err := tx.Exec(ctx,
			`update ownership set owner_term = owner_term + 1, host_epoch = $1, updated_at = now() where slot = $2`,
			epochNew, slotKey); err != nil {
			_ = tx.Rollback(ctx)
			done <- result{err: err}
			return
		}
		if err := tx.Commit(ctx); err != nil {
			done <- result{err: err}
			return
		}
		done <- result{newEpoch: epochNew, blockedFor: blocked}
	}()

	time.Sleep(1200 * time.Millisecond)
	commitAt := time.Now()
	if err := oldTx.Commit(ctx); err != nil {
		return []step{{Name: "takeover waits for in-flight old-epoch transaction", OK: false, Error: err.Error()}}
	}

	select {
	case r := <-done:
		if r.err != nil {
			return []step{{Name: "takeover waits for in-flight old-epoch transaction", OK: false, Error: r.err.Error()}}
		}
		hold := commitAt.Sub(oldHoldsLock)
		ok := r.blockedFor >= 900*time.Millisecond && r.newEpoch == epochNew
		detail := fmt.Sprintf("old epoch %q held the share lock for %s; takeover blocked %s before committing %q",
			seenByOld, hold.Round(time.Millisecond), r.blockedFor.Round(time.Millisecond), r.newEpoch)
		return []step{{
			Name:    "takeover waits for in-flight old-epoch transaction",
			OK:      ok,
			Detail:  detail,
			Metrics: map[string]any{
				"old_epoch":                  seenByOld,
				"new_epoch":                  r.newEpoch,
				"old_hold_ms":                hold.Milliseconds(),
				"takeover_blocked_ms":        r.blockedFor.Milliseconds(),
				"old_commit_unix_nano":       commitAt.UnixNano(),
			},
		}}
	case <-time.After(15 * time.Second):
		return []step{{Name: "takeover waits for in-flight old-epoch transaction", OK: false,
			Error: "takeover did not return within 15s"}}
	}
}

// staleEpochIsRejected shows that a transaction still carrying the old epoch fails its
// ownership re-check, and that a conditional CAS update based on the old epoch matches no row.
func staleEpochIsRejected(ctx context.Context, dsn string) []step {
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return []step{{Name: "stale epoch rejected by ownership re-check", OK: false, Error: err.Error()}}
	}
	defer c.Close(ctx)

	tx, err := c.Begin(ctx)
	if err != nil {
		return []step{{Name: "stale epoch rejected by ownership re-check", OK: false, Error: err.Error()}}
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var current string
	if err := tx.QueryRow(ctx,
		`select host_epoch from ownership where slot=$1 for share`, slotKey).Scan(&current); err != nil {
		return []step{{Name: "stale epoch rejected by ownership re-check", OK: false, Error: err.Error()}}
	}
	recheckOK := current == epochNew
	expected := epochOld
	checkMatches := current == expected

	tag, err := tx.Exec(ctx,
		`update ownership set updated_at = now() where slot=$1 and host_epoch=$2`, slotKey, expected)
	if err != nil {
		return []step{{Name: "stale epoch rejected by ownership re-check", OK: false, Error: err.Error()}}
	}
	casRows := tag.RowsAffected()

	ok := recheckOK && !checkMatches && casRows == 0
	return []step{{
		Name:   "stale epoch rejected by ownership re-check",
		OK:     ok,
		Detail: fmt.Sprintf("locked read returned %q; expected old epoch %q; CAS rows affected=%d", current, expected, casRows),
		Metrics: map[string]any{
			"observed_epoch":   current,
			"stale_epoch":      expected,
			"cas_rows_affected": casRows,
		},
	}}
}

// takeoverRespectsLockTimeout shows that a takeover waiting on a held ownership row fails
// with lock_not_available instead of implicitly succeeding, matching the "stay not ready
// on timeout" rule.
func takeoverRespectsLockTimeout(ctx context.Context, dsn string) []step {
	name := "takeover times out without stealing ownership"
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
		`select host_epoch from ownership where slot=$1 for share`, slotKey).Scan(&held); err != nil {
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
		`select host_epoch from ownership where slot=$1 for update`, slotKey).Scan(&ignored)
	elapsed := time.Since(start)

	var pgErr *pgconn.PgError
	timedOut := errors.As(err, &pgErr) && pgErr.Code == "55P03"
	ok := timedOut && elapsed < 5*time.Second
	detail := fmt.Sprintf("attempted takeover returned %v after %s", err, elapsed.Round(time.Millisecond))
	return []step{{
		Name:    name,
		OK:      ok,
		Detail:  detail,
		Metrics: map[string]any{"elapsed_ms": elapsed.Milliseconds(), "sqlstate": sqlState(err)},
	}}
}

func committedFactsSurviveHandover(ctx context.Context, dsn string) []step {
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return []step{{Name: "committed old-epoch facts survive handover", OK: false, Error: err.Error()}}
	}
	defer c.Close(ctx)

	var oldFacts, newFacts int
	if err := c.QueryRow(ctx, `select count(*) from facts where epoch=$1`, epochOld).Scan(&oldFacts); err != nil {
		return []step{{Name: "committed old-epoch facts survive handover", OK: false, Error: err.Error()}}
	}
	if err := c.QueryRow(ctx, `select count(*) from facts where epoch=$1`, epochNew).Scan(&newFacts); err != nil {
		return []step{{Name: "committed old-epoch facts survive handover", OK: false, Error: err.Error()}}
	}
	return []step{{
		Name:    "committed old-epoch facts survive handover",
		OK:      oldFacts == 1 && newFacts == 0,
		Detail:  fmt.Sprintf("rows written under %q=%d, rows written under %q=%d", epochOld, oldFacts, epochNew, newFacts),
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
	write(out, rep)
	os.Exit(1)
}

func write(out string, rep report) {
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "mkdir:", err)
	}
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, "marshal:", err)
		return
	}
	if err := os.WriteFile(out, append(b, '\n'), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "write:", err)
		return
	}
	fmt.Printf("verdict=%s steps=%d evidence=%s\n", rep.Verdict, len(rep.Steps), out)
	for _, s := range rep.Steps {
		status := "PASS"
		if !s.OK {
			status = "FAIL"
		}
		fmt.Printf("[%s] %s — %s\n", status, s.Name, s.Detail+s.Error)
	}
}
