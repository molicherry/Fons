//go:build fons_data

package postgres

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
)

type transactionKey struct{}

func (s *Store) Read(ctx context.Context, fn func(context.Context, storage.Tx) error) error {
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
		return err
	}
	defer raw.Rollback()
	o, err := scanOwner(raw.QueryRowContext(ctx, "SELECT "+ownershipColumns+" FROM "+s.table+" WHERE slot=1 AND format_version=1"+suffix))
	if err != nil {
		return err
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
		return known(err)
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = raw.Commit(); err != nil {
		var pg *pgconn.PgError
		if read || errors.As(err, &pg) && (pg.Code == "40001" || pg.Code == "40P01" || strings.HasPrefix(pg.Code, "23")) {
			return known(err)
		}
		return errors.Join(storage.ErrCommitUnknown, err)
	}
	if tx.receipt && s.receipts.Load() < seedThreshold {
		s.receipts.Add(1)
	}
	return nil
}
func known(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case "23505", "40001", "40P01":
			return fault.New("CONFLICT", "transaction.retry-required")
		}
	}
	return err
}

type transaction struct {
	raw      *sql.Tx
	identity string
	read     bool
	receipt  bool
	closed   atomic.Bool
	scope    *byte
}

// ReceiptWritten only marks the transaction. An abort or an uncertain
// commit must not advance the confirmed sample.
func (t *transaction) ReceiptWritten() {
	if !t.read && !t.closed.Load() {
		t.receipt = true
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

// Owner repositories use a deliberately small single-statement SQL dialect.
// PostgreSQL's read-only transaction is the independent read barrier.
// Migrations use a separate trusted path. Values only enter through parameters.
func (t *transaction) bind(q string) (string, error) {
	if t.closed.Load() {
		return "", storage.ErrTransactionClosed
	}
	q = strings.TrimSpace(q)
	fields := strings.Fields(q)
	invalid := errors.New("unsupported repository SQL")
	if len(fields) == 0 {
		return "", invalid
	}
	switch strings.ToUpper(fields[0]) {
	case "SELECT":
	// Treat every WITH statement as a potential data modification.
	case "INSERT", "DELETE", "UPDATE", "WITH":
		if t.read {
			return "", storage.ErrReadOnly
		}
	default:
		return "", invalid
	}
	var b strings.Builder
	n := 0
	quote := byte(0)
	for i := 0; i < len(q); i++ {
		c := q[i]
		if quote != 0 {
			b.WriteByte(c)
			if c == quote {
				if i+1 < len(q) && q[i+1] == quote {
					i++
					b.WriteByte(c)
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
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
			continue
		case ';', '$', '\\':
			return "", invalid
		case '/', '-':
			if strings.HasPrefix(q[i:], "/*") || strings.HasPrefix(q[i:], "--") {
				return "", invalid
			}
		}
		b.WriteByte(c)
	}
	if quote != 0 {
		return "", invalid
	}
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
	return t.raw.ExecContext(c, stmt, args...)
}
func (t *transaction) Query(c context.Context, q string, args ...any) (storage.Rows, error) {
	stmt, err := t.bind(q)
	if err != nil {
		return nil, err
	}
	rs, err := t.raw.QueryContext(c, stmt, args...)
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
	return row{t, t.raw.QueryRowContext(c, stmt, args...), nil}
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
