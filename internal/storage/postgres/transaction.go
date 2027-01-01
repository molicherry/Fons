//go:build fons_data

package postgres

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5/pgconn"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
)

type transactionKey struct{}

func (s *Store) Read(ctx context.Context, fn func(context.Context, storage.Tx) error) error {
	if p, ok := ctx.Value(operationRead{}).(*initialRead); ok && p.owner == s.own &&
		ctx.Value(transactionKey{}) == nil && p.used.CompareAndSwap(false, true) {
		if done, err := s.probe(ctx, p.key, fn); done {
			return err
		}
	}
	return s.run(ctx, s.own.HostEpoch, true, false, func(c context.Context, t *transaction) error { return fn(c, t) })
}
func (s *Store) Write(ctx context.Context, epoch string, fn func(context.Context, storage.Tx) error) error {
	if s.receipts.Load() >= seedThreshold && ctx.Err() == nil && epoch == s.own.HostEpoch &&
		ctx.Value(transactionKey{}) == nil && s.seeded.CompareAndSwap(false, true) {
		s.seedPlans(ctx, epoch)
	}
	return s.run(ctx, epoch, false, false, func(c context.Context, t *transaction) error { return fn(c, t) })
}

// Barrier serializes reconciliation against every earlier target writer,
// including a write whose COMMIT confirmation was lost.
func (s *Store) Barrier(ctx context.Context) error {
	return s.run(ctx, s.own.HostEpoch, false, true, func(context.Context, *transaction) error { return nil })
}
func (s *Store) run(ctx context.Context, epoch string, read, barrier bool, fn func(context.Context, *transaction) error) error {
	if ctx.Value(transactionKey{}) != nil {
		return storage.ErrNestedTransaction
	}
	if epoch != s.own.HostEpoch {
		return storage.ErrOwnershipLost
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := s.Verify(ctx); err != nil {
		return err
	}
	opts := &sql.TxOptions{Isolation: sql.LevelReadCommitted}
	suffix := " FOR SHARE"
	if barrier {
		suffix = " FOR UPDATE"
	}
	if read {
		opts.Isolation = sql.LevelRepeatableRead
		opts.ReadOnly = true
		suffix = ""
	}
	raw, err := s.db.BeginTx(ctx, opts)
	if err != nil {
		return beforeCommit(ctx, err)
	}
	defer raw.Rollback()
	o, err := scanOwner(raw.QueryRowContext(ctx, "SELECT "+ownershipColumns+" FROM "+s.table+" WHERE slot=1 AND format_version=1"+suffix))
	if err != nil {
		return beforeCommit(ctx, err)
	}
	if o != s.own {
		s.lost.Store(true)
		return storage.ErrOwnershipLost
	}
	tx := &transaction{raw: raw, identity: s.own.StorageIdentity, read: read, scope: new(byte)}
	err = func() error {
		defer tx.closed.Store(true)
		return fn(context.WithValue(ctx, transactionKey{}, true), tx)
	}()
	if err != nil {
		return known(beforeCommit(ctx, err))
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	var started commitTime
	if tx.receipts > 0 {
		started = startCommit()
	}
	if err = raw.Commit(); err != nil {
		var pg *pgconn.PgError
		if read || errors.As(err, &pg) && (pg.Code == "40001" || pg.Code == "40P01" || strings.HasPrefix(pg.Code, "23")) {
			return known(err)
		}
		return errors.Join(storage.ErrCommitUnknown, err)
	}
	if tx.receipts > 0 {
		s.sampleCommit(started)
		if s.receipts.Load() < seedThreshold {
			s.receipts.Add(tx.receipts)
		}
	}
	return nil
}

// PostgreSQL can report a canceled statement before the Go deadline
// callback runs. database/sql can instead finish rolling back while a
// statement returns. Only classify a single failure before COMMIT, and
// only after this transaction's own deadline. An operator can cancel a
// query (57014) at any time.
func beforeCommit(ctx context.Context, err error) error {
	end, ok := ctx.Deadline()
	if !ok || time.Until(end) > 0 || ctx.Err() == context.Canceled {
		return err
	}
	// Follow single wrappers such as pgconn.PrepareError. A joined
	// error can also carry ownership loss or an uncertain outcome.
	for cause := err; cause != nil; cause = errors.Unwrap(cause) {
		switch cause {
		case context.Canceled, driver.ErrBadConn, sql.ErrConnDone, sql.ErrTxDone:
			return context.DeadlineExceeded
		}
		if pg, ok := cause.(*pgconn.PgError); ok && pg.Code == "57014" {
			return context.DeadlineExceeded
		}
	}
	return err
}

func known(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case "23505", "40001", "40P01":
			// A callback may join a constraint error with a stronger
			// storage signal. Leave that signal for the source fence.
			if errors.Is(err, storage.ErrCommitUnknown) || errors.Is(err, storage.ErrOwnershipLost) {
				return err
			}
			return fault.New("CONFLICT", "transaction.retry-required")
		}
	}
	return err
}

type transaction struct {
	raw      *sql.Tx
	identity string
	read     bool
	receipts uint32
	closed   atomic.Bool
	scope    *byte
	physical context.Context
	snapshot *operationSnapshot
}

// ReceiptWritten only marks the transaction. An abort or an uncertain
// commit must not advance the confirmed sample.
func (t *transaction) ReceiptWritten() {
	if !t.read && !t.closed.Load() {
		t.receipts = 1
	}
}

// TransactionScope identifies a live repository callback. A caller that
// remembers this opaque token cannot use it to access the transaction.
func (t *transaction) TransactionScope() *byte {
	if t.closed.Load() {
		return nil
	}
	return t.scope
}

func (t *transaction) PostgresDialect() bool { return true }

func (t *transaction) SourceIdentity() string { return t.identity }

var errRepositorySQL = errors.New("unsupported repository SQL")

// Owner repositories use a deliberately small single-statement SQL dialect.
// PostgreSQL's read-only transaction is the independent read barrier.
// Migrations use a separate trusted path. Values only enter through parameters.
func (t *transaction) bind(q string) (string, error) {
	if t.closed.Load() {
		return "", storage.ErrTransactionClosed
	}
	if t.snapshot != nil {
		return "", errRepositorySQL
	}
	q = strings.TrimSpace(q)
	keyword := q
	if i := strings.IndexFunc(q, unicode.IsSpace); i >= 0 {
		keyword = q[:i]
	}
	switch strings.ToUpper(keyword) {
	case "SELECT":
	// Treat every WITH statement as a potential data modification.
	case "INSERT", "DELETE", "UPDATE", "WITH":
		if t.read {
			return "", storage.ErrReadOnly
		}
	default:
		return "", errRepositorySQL
	}
	// Scan the entire statement even when it has no parameters. Only
	// copy spans that need a numbered placeholder between them.
	var b strings.Builder
	start, n := 0, 0
	quote := byte(0)
	for i := 0; i < len(q); i++ {
		c := q[i]
		if quote != 0 {
			if c == quote {
				if i+1 < len(q) && q[i+1] == quote {
					i++
				} else {
					quote = 0
				}
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case '?':
			if n == 0 {
				// Allow for the 17 parameters in the receipt insert.
				// Longer statements grow on demand.
				b.Grow(len(q) + 32)
			}
			b.WriteString(q[start:i])
			start = i + 1
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
		case ';', '$', '\\':
			return "", errRepositorySQL
		case '/', '-':
			if strings.HasPrefix(q[i:], "/*") || strings.HasPrefix(q[i:], "--") {
				return "", errRepositorySQL
			}
		}
	}
	if quote != 0 {
		return "", errRepositorySQL
	}
	if n == 0 {
		return q, nil
	}
	b.WriteString(q[start:])
	return b.String(), nil
}
func (t *transaction) Exec(c context.Context, q string, args ...any) (sql.Result, error) {
	stmt, err := t.bind(q)
	if err != nil {
		return nil, err
	}
	if t.read {
		return nil, storage.ErrReadOnly
	}
	return t.raw.ExecContext(t.statementContext(c), stmt, args...)
}
func (t *transaction) Query(c context.Context, q string, args ...any) (storage.Rows, error) {
	stmt, err := t.bind(q)
	if err != nil {
		return nil, err
	}
	rs, err := t.raw.QueryContext(t.statementContext(c), stmt, args...)
	if err != nil {
		return nil, err
	}
	return &rows{rs, t}, nil
}
func (t *transaction) QueryRow(c context.Context, q string, args ...any) storage.Row {
	stmt, err := t.bind(q)
	if err != nil {
		return row{tx: t, err: err}
	}
	return row{t, t.raw.QueryRowContext(t.statementContext(c), stmt, args...), nil}
}

type row struct {
	tx  *transaction
	raw *sql.Row
	err error
}

func (r row) Scan(dest ...any) error {
	if r.tx.closed.Load() {
		return storage.ErrTransactionClosed
	}
	if r.err != nil {
		return r.err
	}
	return r.raw.Scan(dest...)
}

type rows struct {
	*sql.Rows
	tx *transaction
}

func (r *rows) Next() bool { return !r.tx.closed.Load() && r.Rows.Next() }
func (r *rows) Scan(dest ...any) error {
	if r.tx.closed.Load() {
		return storage.ErrTransactionClosed
	}
	return r.Rows.Scan(dest...)
}
func (r *rows) Err() error {
	if r.tx.closed.Load() {
		return storage.ErrTransactionClosed
	}
	return r.Rows.Err()
}
