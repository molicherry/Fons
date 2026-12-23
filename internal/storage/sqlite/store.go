// Package sqlite implements the single-local-file F1 storage adapter.
package sqlite

import (
	"context"
	"crypto/rand"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"fons.dev/fons/internal/storage"
	_ "modernc.org/sqlite"
)

const ownershipDDL = `CREATE TABLE fons_ownership (
 slot INTEGER PRIMARY KEY CHECK (slot=1),
 app_id TEXT NOT NULL UNIQUE CHECK (length(app_id) BETWEEN 1 AND 255),
 format_version INTEGER NOT NULL CHECK (format_version=1),
 storage_identity TEXT NOT NULL CHECK (length(storage_identity)=32 AND storage_identity NOT GLOB '*[^0-9a-f]*'),
 owner_lineage TEXT NOT NULL CHECK (length(owner_lineage)=32 AND owner_lineage NOT GLOB '*[^0-9a-f]*'),
 owner_term INTEGER NOT NULL CHECK (typeof(owner_term)='integer' AND owner_term>0),
 host_epoch TEXT NOT NULL CHECK (length(host_epoch) BETWEEN 1 AND 128),
 changed_at INTEGER NOT NULL CHECK (typeof(changed_at)='integer' AND changed_at>=0))`

type Store struct {
	db  *sql.DB
	own storage.Ownership
	// SQLite has one writer. Wait here rather than holding WAL readers'
	// connections while competing in BEGIN IMMEDIATE's busy handler.
	writer chan struct{}
}

var _ storage.Database = (*Store)(nil)

// Open requires the caller to hold the exclusive, normalized physical-store
// lock until after Close. Initialization never adopts a nonempty unknown store.
// Ownership handover commits before any general-table migration is possible.
func Open(ctx context.Context, path, appID string, initialize bool) (*Store, error) {
	if !utf8.ValidString(appID) || len(appID) == 0 || len(appID) > 255 || strings.ContainsRune(appID, '\x00') {
		return nil, errors.New("invalid application identity")
	}
	if path == "" || path == ":memory:" {
		return nil, errors.New("SQLite requires a local file")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err = preflight(ctx, abs, appID, initialize); err != nil {
		return nil, err
	}
	u := FileURL(abs)
	q := u.Query()
	if initialize {
		q.Set("mode", "rwc")
	} else {
		q.Set("mode", "rw")
	}
	for _, pragma := range []string{"busy_timeout(3000)", "foreign_keys(1)", "journal_mode(WAL)", "synchronous(FULL)"} {
		q.Add("_pragma", pragma)
	}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)
	s := &Store{db: db, writer: make(chan struct{}, 1)}
	if err = s.bootstrap(ctx, appID, initialize); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func preflight(ctx context.Context, path, appID string, initialize bool) error {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		if initialize {
			return nil
		}
		return fmt.Errorf("database is not initialized: %w", err)
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("database must be a regular local file")
	}
	if info.Size() == 0 {
		if initialize {
			return nil
		}
		return errors.New("database is not initialized")
	}
	u := FileURL(path)
	u.RawQuery = "mode=ro"
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	defer db.Close()
	var count int
	if err = db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE name='fons_ownership' AND type='table'").Scan(&count); err != nil {
		return fmt.Errorf("database preflight: %w", err)
	}
	if count == 0 {
		if err = db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE name NOT LIKE 'sqlite_%'").Scan(&count); err != nil {
			return err
		}
		if count != 0 || !initialize {
			return errors.New("database has no recognized ownership record")
		}
		return nil
	}
	_, err = readOwnership(ctx, db, appID)
	return err
}

type rowQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readOwnership(ctx context.Context, q rowQuerier, appID string) (storage.Ownership, error) {
	var own storage.Ownership
	var format, slot, count int
	if err := q.QueryRowContext(ctx, "SELECT count(*) FROM fons_ownership").Scan(&count); err != nil {
		return own, fmt.Errorf("ownership format: %w", err)
	}
	if count != 1 {
		return own, errors.New("ownership record must occupy exactly one fixed slot")
	}
	err := q.QueryRowContext(ctx, "SELECT slot,app_id,format_version,storage_identity,owner_lineage,owner_term,host_epoch FROM fons_ownership").Scan(&slot, &own.AppID, &format, &own.StorageIdentity, &own.OwnerLineage, &own.OwnerTerm, &own.HostEpoch)
	if err != nil {
		return own, fmt.Errorf("ownership format: %w", err)
	}
	if slot != 1 || format != 1 || own.AppID != appID || own.OwnerTerm < 1 || !hexIdentity(own.StorageIdentity) || !hexIdentity(own.OwnerLineage) || len(own.HostEpoch) < 1 || len(own.HostEpoch) > 128 {
		return own, errors.New("database application or ownership format is incompatible")
	}
	return own, nil
}

func hexIdentity(s string) bool {
	if len(s) != 32 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func randomIdentity() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func (s *Store) bootstrap(ctx context.Context, appID string, initialize bool) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	defer rollback(conn)
	if _, err = conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	var count int
	if err = conn.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE name='fons_ownership' AND type='table'").Scan(&count); err != nil {
		return err
	}
	var own storage.Ownership
	if count == 0 {
		if !initialize {
			return errors.New("database is not initialized")
		}
		if err = conn.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE name NOT LIKE 'sqlite_%'").Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			return errors.New("refusing to initialize an unknown nonempty database")
		}
		if _, err = conn.ExecContext(ctx, ownershipDDL); err != nil {
			return err
		}
		own.AppID, own.OwnerTerm = appID, 1
		if own.StorageIdentity, err = randomIdentity(); err != nil {
			return err
		}
		if own.OwnerLineage, err = randomIdentity(); err != nil {
			return err
		}
		if own.HostEpoch, err = randomIdentity(); err != nil {
			return err
		}
		_, err = conn.ExecContext(ctx, "INSERT INTO fons_ownership(slot,app_id,format_version,storage_identity,owner_lineage,owner_term,host_epoch,changed_at) VALUES(1,?,1,?,?,?,?,?)", own.AppID, own.StorageIdentity, own.OwnerLineage, own.OwnerTerm, own.HostEpoch, time.Now().UnixMilli())
	} else {
		if own, err = readOwnership(ctx, conn, appID); err != nil {
			return err
		}
		if own.OwnerTerm == math.MaxInt64 {
			return errors.New("ownership term exhausted")
		}
		own.OwnerTerm++
		if own.HostEpoch, err = randomIdentity(); err != nil {
			return err
		}
		_, err = conn.ExecContext(ctx, "UPDATE fons_ownership SET owner_term=?,host_epoch=?,changed_at=? WHERE slot=1", own.OwnerTerm, own.HostEpoch, time.Now().UnixMilli())
	}
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if _, err = conn.ExecContext(ctx, "COMMIT"); err != nil {
		return fmt.Errorf("%w: ownership handover: %v", storage.ErrCommitUnknown, err)
	}
	s.own = own
	return nil
}

func (s *Store) AppID() string                { return s.own.AppID }
func (s *Store) Ownership() storage.Ownership { return s.own }
func (s *Store) Close() error                 { return s.db.Close() }

type transactionKey struct{}

func (s *Store) Read(ctx context.Context, fn func(context.Context, storage.Tx) error) error {
	return s.transaction(ctx, "", true, fn)
}

func (s *Store) Write(ctx context.Context, epoch string, fn func(context.Context, storage.Tx) error) error {
	return s.transaction(ctx, epoch, false, fn)
}

func (s *Store) acquireWriter(ctx context.Context) error {
	select {
	case s.writer <- struct{}{}:
		return nil
	default:
	}
	// Internal callers without a command deadline still have a finite wait.
	wait, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	select {
	case s.writer <- struct{}{}:
		return nil
	case <-wait.Done():
		return wait.Err()
	}
}

func (s *Store) transaction(ctx context.Context, epoch string, readOnly bool, fn func(context.Context, storage.Tx) error) error {
	if ctx.Value(transactionKey{}) != nil {
		return storage.ErrNestedTransaction
	}
	if fn == nil {
		return errors.New("nil transaction callback")
	}
	if !readOnly {
		if err := s.acquireWriter(ctx); err != nil {
			return err
		}
		defer func() { <-s.writer }()
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if readOnly {
		if _, err = conn.ExecContext(ctx, "PRAGMA query_only=ON"); err != nil {
			discard(conn)
			return err
		}
		defer func() {
			cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if _, e := conn.ExecContext(cleanup, "PRAGMA query_only=OFF"); e != nil {
				discard(conn)
			}
		}()
	}
	begin := "BEGIN IMMEDIATE"
	if readOnly {
		begin = "BEGIN"
	}
	committed := false
	defer func() {
		if !committed {
			rollback(conn)
		}
	}()
	if _, err = conn.ExecContext(ctx, begin); err != nil {
		return err
	}
	if !readOnly {
		var actual string
		if err = conn.QueryRowContext(ctx, "SELECT host_epoch FROM fons_ownership WHERE slot=1 AND app_id=?", s.own.AppID).Scan(&actual); err != nil || epoch == "" || actual != epoch || epoch != s.own.HostEpoch {
			return fmt.Errorf("%w: epoch mismatch or unavailable", storage.ErrOwnershipLost)
		}
	}
	tx := &transaction{conn: conn, readOnly: readOnly, sourceIdentity: s.own.StorageIdentity}
	tx.active.Store(true)
	defer tx.finish()
	if err = fn(context.WithValue(ctx, transactionKey{}, true), tx); err != nil {
		return err
	}
	tx.finish()
	if err = ctx.Err(); err != nil {
		return err
	}
	if _, err = conn.ExecContext(ctx, "COMMIT"); err != nil {
		if readOnly {
			return err
		}
		return fmt.Errorf("%w: %v", storage.ErrCommitUnknown, err)
	}
	committed = true
	return nil
}

func discard(conn *sql.Conn) { _ = conn.Raw(func(any) error { return driver.ErrBadConn }) }

func rollback(conn *sql.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := conn.ExecContext(ctx, "ROLLBACK")
	// A successful COMMIT leaves no transaction. Other failures must not return
	// a still-open write transaction to the pool.
	if err != nil && !strings.Contains(err.Error(), "no transaction is active") {
		discard(conn)
	}
}

type transaction struct {
	conn           *sql.Conn
	sourceIdentity string
	readOnly       bool
	active         atomic.Bool
	mu             sync.Mutex
	rows           []*rows
}

func (t *transaction) SourceIdentity() string { return t.sourceIdentity }

func (t *transaction) finish() {
	if !t.active.Swap(false) {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, r := range t.rows {
		_ = r.raw.Close()
	}
}

func (t *transaction) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if !t.active.Load() {
		return nil, storage.ErrTransactionClosed
	}
	if t.readOnly {
		return nil, storage.ErrReadOnly
	}
	if err := validateSQL(query, false); err != nil {
		return nil, err
	}
	return t.conn.ExecContext(ctx, query, args...)
}

func (t *transaction) Query(ctx context.Context, query string, args ...any) (storage.Rows, error) {
	if !t.active.Load() {
		return nil, storage.ErrTransactionClosed
	}
	if err := validateSQL(query, t.readOnly); err != nil {
		return nil, err
	}
	raw, err := t.conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	r := &rows{raw: raw, tx: t}
	t.mu.Lock()
	t.rows = append(t.rows, r)
	t.mu.Unlock()
	return r, nil
}

func (t *transaction) QueryRow(ctx context.Context, query string, args ...any) storage.Row {
	r, err := t.Query(ctx, query, args...)
	if err != nil {
		return row{err: err}
	}
	return row{rows: r}
}

type rows struct {
	raw *sql.Rows
	tx  *transaction
}

func (r *rows) Next() bool { return r.tx.active.Load() && r.raw.Next() }
func (r *rows) Scan(dest ...any) error {
	if !r.tx.active.Load() {
		return storage.ErrTransactionClosed
	}
	return r.raw.Scan(dest...)
}
func (r *rows) Err() error {
	if !r.tx.active.Load() {
		return storage.ErrTransactionClosed
	}
	return r.raw.Err()
}
func (r *rows) Close() error { return r.raw.Close() }

type row struct {
	rows storage.Rows
	err  error
}

func (r row) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	defer r.rows.Close()
	if !r.rows.Next() {
		if err := r.rows.Err(); err != nil {
			return err
		}
		return sql.ErrNoRows
	}
	return r.rows.Scan(dest...)
}

// validateSQL prevents accidental escape from the adapter's transaction and
// query-only scope. Trusted owners still own the SQL they supply; this is not a
// security sandbox for hostile native modules.
func validateSQL(query string, readOnly bool) error {
	start := true
	for i := 0; i < len(query); {
		c := query[i]
		if c == '-' && i+1 < len(query) && query[i+1] == '-' {
			for i < len(query) && query[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < len(query) && query[i+1] == '*' {
			end := strings.Index(query[i+2:], "*/")
			if end < 0 {
				return errors.New("unterminated SQL comment")
			}
			i += end + 4
			continue
		}
		if c == '\'' || c == '"' || c == '`' || c == '[' {
			quote := c
			if c == '[' {
				quote = ']'
			}
			i++
			for i < len(query) {
				if query[i] == quote {
					i++
					if i < len(query) && query[i] == quote {
						i++
						continue
					}
					break
				}
				i++
			}
			continue
		}
		if c == ';' {
			start = true
			i++
			continue
		}
		if c == ' ' || c == '\n' || c == '\t' || c == '\r' {
			i++
			continue
		}
		if start {
			j := i
			for j < len(query) && (query[j] >= 'a' && query[j] <= 'z' || query[j] >= 'A' && query[j] <= 'Z') {
				j++
			}
			word := strings.ToUpper(query[i:j])
			switch word {
			case "BEGIN", "COMMIT", "END", "ROLLBACK", "SAVEPOINT", "RELEASE", "ATTACH", "DETACH", "PRAGMA", "VACUUM":
				return errors.New("transaction-control SQL is reserved to the adapter")
			}
			if readOnly && word != "SELECT" && word != "WITH" && word != "EXPLAIN" {
				return storage.ErrReadOnly
			}
			start = false
			if j > i {
				i = j
				continue
			}
		}
		i++
	}
	return nil
}
