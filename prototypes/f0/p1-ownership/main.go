// Command p1-ownership exercises the PostgreSQL ownership and epoch protocol
// against a real server, including lock-holder disconnection and serialization
// conflicts.
package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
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
	epochOld   = "epoch-1"
	epochNew   = "epoch-2"
	lineage    = "lineage-1"
	defaultDSN = "postgres://postgres:f0proto@127.0.0.1:55432/fons?sslmode=disable"
)

var lockKey int64 = 8421

type step struct {
	CaseID   string         `json:"case_id"`
	Status   string         `json:"status"`
	Expected string         `json:"expected"`
	Actual   map[string]any `json:"actual,omitempty"`
	Name     string         `json:"name"`
	OK       bool           `json:"ok"`
	Detail   string         `json:"detail,omitempty"`
	Metrics  map[string]any `json:"metrics,omitempty"`
	Error    string         `json:"error,omitempty"`
}

type report struct {
	Experiment  string          `json:"experiment"`
	StartedAt   string          `json:"started_at"`
	FinishedAt  string          `json:"finished_at"`
	Environment map[string]any  `json:"environment"`
	Steps       []step          `json:"steps"`
	Verdict     string          `json:"verdict"`
	Cases       map[string]step `json:"cases"`
}

func main() { os.Exit(commandMain()) }

func commandMain() int {
	dsn := flag.String("dsn", defaultDSN, "PostgreSQL DSN; a private fixture schema is created")
	out := flag.String("out", "evidence/p1-ownership.json", "evidence output path")
	timeout := flag.Duration("timeout", 30*time.Second, "maximum duration of each experiment")
	worker := flag.String("worker", "", "internal helper process role")
	flag.Parse()
	if *worker != "" {
		return workerMain(*worker)
	}
	if *timeout <= 0 {
		fmt.Fprintln(os.Stderr, "timeout must be positive")
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*(*timeout))
	defer cancel()
	rep := report{Experiment: "F0-E01 PostgreSQL ownership and epoch ordering", StartedAt: stamp(), Cases: map[string]step{},
		Environment: map[string]any{"go_version": runtime.Version(), "go_os": runtime.GOOS, "go_arch": runtime.GOARCH, "case_timeout_ms": timeout.Milliseconds()}}
	finish := func(status string, failure error) int {
		rep.Verdict, rep.FinishedAt = status, stamp()
		if failure != nil {
			rep.Steps = append(rep.Steps, step{CaseID: "environment", Name: "environment", Status: status, Error: failure.Error()})
		}
		if err := write(*out, rep); err != nil {
			fmt.Fprintln(os.Stderr, "write evidence:", err)
			return 1
		}
		if status == "blocked" {
			return 2
		}
		if status != "passed" {
			return 1
		}
		return 0
	}
	config, err := pgx.ParseConfig(*dsn)
	if err != nil {
		return finish("blocked", err)
	}
	rep.Environment["dsn_host"] = fmt.Sprintf("%s:%d", config.Host, config.Port)
	rep.Environment["database"] = config.Database
	admin, err := pgx.Connect(ctx, *dsn)
	if err != nil {
		return finish("blocked", err)
	}
	defer func() {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), time.Second)
		defer closeCancel()
		_ = admin.Close(closeCtx)
	}()
	var seed [8]byte
	if _, err := rand.Read(seed[:]); err != nil {
		return finish("failed", err)
	}
	schema := "f0_p1_" + hex.EncodeToString(seed[:])
	lockKey = int64(binary.BigEndian.Uint64(seed[:]) & 0x7fffffffffffffff)
	if lockKey == 0 {
		lockKey = 1
	}
	if _, err := admin.Exec(ctx, "create schema "+pgx.Identifier{schema}.Sanitize()); err != nil {
		return finish("blocked", err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = admin.Exec(cleanup, "drop schema "+pgx.Identifier{schema}.Sanitize()+" cascade")
	}()
	*dsn, err = withSearchPath(*dsn, schema)
	if err != nil {
		return finish("failed", err)
	}
	if _, err := admin.Exec(ctx, "select set_config('search_path',$1,false)", schema); err != nil {
		return finish("failed", err)
	}
	var version string
	if err := admin.QueryRow(ctx, "select version()").Scan(&version); err != nil {
		return finish("failed", err)
	}
	rep.Environment["postgres_version"], rep.Environment["fixture_schema"] = version, schema
	rep.Environment["advisory_lock_key"] = fmt.Sprint(lockKey)
	if err := setup(ctx, admin); err != nil {
		return finish("failed", err)
	}
	cases := []struct {
		id, expected string
		run          func(context.Context, string) []step
	}{
		{"A01-03.lock-loss", "two helper processes; database lock graph proves H2 waits for H1; old fact is visible inside the new-epoch transaction", lockHandoverWithInFlightTransaction},
		{"A01-03.stale-write", "old epoch business write rejected without facts or receipts; current epoch positive control commits both", staleEpochIsRejected},
		{"F0-E01.timeout", "takeover fails with 55P03 without changing epoch", takeoverRespectsLockTimeout},
		{"F0-E01.disconnect", "terminate the waiting takeover backend; it fails without changing facts or epoch", takeoverDisconnection},
		{"F0-E01.serialization", "concurrent SERIALIZABLE writer fails with 40001 after observed lock waiting", serializationConflictIsReported},
		{"P1.statement-timeout", "statement timeout returns 57014", statementTimeoutIsClassified},
		{"P1.deadlock", "both first locks are observed before release; exactly one 40P01", deadlockIsDetected},
		{"P1.competing-takeovers", "both candidates are waiting before release; exactly one epoch wins", simultaneousTakeoversOnlyOneWins},
		{"A01-03.durable-facts", "committed old facts and positive-control receipts survive takeover", committedFactsSurviveHandover},
	}
	verdict := "passed"
	for _, c := range cases {
		caseCtx, caseCancel := context.WithTimeout(ctx, *timeout)
		results := c.run(caseCtx, *dsn)
		caseCancel()
		for _, result := range results {
			result.CaseID, result.Expected = c.id, c.expected
			result.Status = "passed"
			if !result.OK {
				result.Status = "failed"
				verdict = "failed"
			}
			result.Actual = result.Metrics
			if result.Actual == nil {
				result.Actual = map[string]any{"ok": result.OK, "error": result.Error, "detail": result.Detail}
			}
			rep.Steps = append(rep.Steps, result)
			rep.Cases[c.id] = result
		}
		if verdict != "passed" {
			break
		}
	}
	for _, c := range cases {
		if _, ok := rep.Cases[c.id]; !ok {
			rep.Cases[c.id] = step{CaseID: c.id, Name: c.id, Status: "not-run", Expected: c.expected}
		}
	}
	return finish(verdict, nil)
}

func stamp() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func setup(ctx context.Context, c *pgx.Conn) error {
	statements := []string{
		`create table ownership (
			slot text primary key,
			owner_lineage text not null,
			owner_term bigint not null check (owner_term > 0),
			host_epoch text not null,
			updated_at timestamptz not null default now()
		)`,
		`create table receipts (operation_id text primary key, epoch text not null)`,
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
	return helperHandover(ctx, dsn)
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
		Name: name, OK: oldFacts == 1 && newFacts == 1,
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

// ConnConfig.ConnString returns the original input; mutating RuntimeParams does
// not serialize a new DSN. Preserve its original options and append the private
// search_path explicitly for both URL and keyword/value DSNs.
func withSearchPath(dsn, schema string) (string, error) {
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		parsed, err := url.Parse(dsn)
		if err != nil {
			return "", err
		}
		query := parsed.Query()
		query.Set("search_path", schema)
		parsed.RawQuery = query.Encode()
		return parsed.String(), nil
	}
	return dsn + " search_path=" + schema, nil
}
