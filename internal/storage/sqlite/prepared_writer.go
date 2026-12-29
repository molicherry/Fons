//go:build fons_web || fons_data

package sqlite

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"fons.dev/fons/internal/storage"
	sqlite3 "modernc.org/sqlite"
)

// OpenWeb opens an existing, locked Web-only workspace. Keep the same
// writer settings, ownership and commit path as Open. Initialization,
// migration SQL and administrative calls do not cache SQL.
func OpenWeb(ctx context.Context, path, appID string) (*WebStore, error) {
	if !filepath.IsAbs(path) || !utf8.ValidString(appID) || len(appID) == 0 || len(appID) > 255 || strings.ContainsRune(appID, 0) {
		return nil, errors.New("invalid SQLite workspace identity")
	}
	if err := preflight(ctx, path, appID, false); err != nil {
		return nil, err
	}
	u := FileURL(path)
	q := u.Query()
	q.Set("mode", "rw")
	for _, pragma := range []string{"busy_timeout(3000)", "foreign_keys(1)", "journal_mode(WAL)", "synchronous(FULL)"} {
		q.Add("_pragma", pragma)
	}
	u.RawQuery = q.Encode()
	connector, err := sqlite3.NewConnector(u.String())
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(commandConnector{connector})
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	s := &Store{db: db, writer: make(chan struct{}, 1)}
	if err = s.bootstrap(ctx, appID, false); err != nil {
		_ = db.Close()
		return nil, err
	}
	// Each reconnect gets both a read-only file handle and SQLite's
	// query_only guard. Never toggle either setting inside this pool.
	q.Set("mode", "ro")
	q.Add("_pragma", "query_only(1)")
	u.RawQuery = q.Encode()
	reader, err := sqlite3.NewConnector(u.String())
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	reads := sql.OpenDB(commandConnector{reader})
	reads.SetMaxOpenConns(readCapacity)
	reads.SetMaxIdleConns(readCapacity)
	return &WebStore{
		Store:   s,
		readers: readPool{db: reads, identity: s.own.StorageIdentity},
		checks:  make(chan struct{}, 2),
		loans:   make(chan struct{}, readCapacity),
		closed:  make(chan struct{}),
	}, nil
}

const readCapacity = 3

// WebStore uses one writer and up to three other connections. Setting
// query_only invalidates prepared SQLite statements on that connection,
// even if the flag does not change. Prefer the other connections for reads.
type WebStore struct {
	*Store
	records recordQueue
	readers readPool
	checks  chan struct{}
	loans   chan struct{}
	closed  chan struct{}
	once    sync.Once
}

func (s *WebStore) Read(ctx context.Context, fn func(context.Context, storage.Tx) error) error {
	if ctx.Value(transactionKey{}) != nil {
		return storage.ErrNestedTransaction
	}
	if fn == nil {
		return errors.New("nil transaction callback")
	}
	select {
	case <-s.closed:
		return sql.ErrConnDone
	default:
	}
	// Leave one preferred reader available to ordinary queries when only
	// record preflight reads are competing. Keep the fourth loan intact.
	if ctx.Value(recordKey{}) == true {
		select {
		case s.checks <- struct{}{}:
			defer func() { <-s.checks }()
		case <-ctx.Done():
			return ctx.Err()
		case <-s.closed:
			return sql.ErrConnDone
		}
	}
	select {
	case s.loans <- struct{}{}:
	default:
		// A fourth reader can borrow the idle writer without bypassing
		// queued writers. Wait for whichever pool becomes available first.
		select {
		case s.loans <- struct{}{}:
		case s.writer <- struct{}{}:
			defer func() { <-s.writer }()
			return s.Store.Read(ctx, fn)
		case <-ctx.Done():
			return ctx.Err()
		case <-s.closed:
			return sql.ErrConnDone
		}
	}
	defer func() { <-s.loans }()
	return s.readers.Read(ctx, fn)
}

// readPool cannot take the writer path. Keep the same checked, single
// snapshot across every read in the callback, including the receipt and
// retry window. Finish outstanding cursors before returning the connection.
type readPool struct {
	db       *sql.DB
	identity string
}

func (p readPool) Read(ctx context.Context, fn func(context.Context, storage.Tx) error) error {
	conn, err := p.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	committed := false
	defer func() {
		if !committed {
			rollback(conn)
		}
	}()
	if _, err = conn.ExecContext(ctx, "BEGIN"); err != nil {
		return err
	}
	tx := &transaction{conn: conn, readOnly: true, sourceIdentity: p.identity}
	tx.active.Store(true)
	err = func() error {
		defer tx.finish()
		return fn(context.WithValue(ctx, transactionKey{}, true), tx)
	}()
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, "COMMIT")
	committed = err == nil
	return err
}

func (s *WebStore) Close() error {
	// Wake readers waiting for either pool outside database/sql.
	s.once.Do(func() { close(s.closed) })
	return errors.Join(s.readers.db.Close(), s.Store.Close())
}

type prepareKey struct{}

// ReuseStatements marks a command whose owner supplies fixed parameterized SQL.
func ReuseStatements(ctx context.Context) context.Context {
	return context.WithValue(ctx, prepareKey{}, true)
}

type commandConnector struct{ driver.Connector }

// Preserve the context, ping and pool health checks of the pinned driver.
type physicalConn interface {
	driver.Conn
	driver.ConnBeginTx
	driver.ConnPrepareContext
	driver.ExecerContext
	driver.QueryerContext
	driver.Pinger
	driver.SessionResetter
	driver.Validator
}

func (c commandConnector) Connect(ctx context.Context) (driver.Conn, error) {
	raw, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	if conn, ok := raw.(physicalConn); ok {
		return &commandConn{physicalConn: conn}, nil
	}
	return raw, nil
}

const writerSlots = 8

type commandStatement interface {
	driver.Stmt
	driver.StmtExecContext
	driver.StmtQueryContext
}

type statement struct {
	text string
	stmt commandStatement
	busy bool
}

func (p *statement) drop() error {
	stmt := p.stmt
	*p = statement{}
	return stmt.Close()
}

// database/sql serializes calls on a driver connection. Keep statements here
// so even ErrBadConn or a failed rollback closes them before the SQLite handle.
type commandConn struct {
	physicalConn
	slots [writerSlots]statement
}

func (c *commandConn) clear() error {
	var err error
	for i := range c.slots {
		if p := &c.slots[i]; p.stmt != nil {
			err = errors.Join(err, p.drop())
		}
	}
	return err
}

func (c *commandConn) Close() error {
	err := c.clear()
	return errors.Join(err, c.physicalConn.Close())
}

// Store.transaction validates SQL before it reaches the driver. Only reuse
// single statements inside command callbacks. Busy or extra statements use
// the original driver path, including a second query before the first Scan.
func (c *commandConn) lookup(ctx context.Context, q string, n int) (*statement, error) {
	if n == 0 || len(q) > 1024 || ctx.Value(prepareKey{}) != true || ctx.Value(transactionKey{}) == nil ||
		!strings.Contains(q, "?") || strings.ContainsAny(q, ";'\"") || strings.Contains(q, "--") || strings.Contains(q, "/*") {
		return nil, nil
	}
	var free *statement
	for i := range c.slots {
		p := &c.slots[i]
		if p.text == q {
			if p.busy {
				return nil, nil
			}
			return p, nil
		}
		if free == nil && p.stmt == nil {
			free = p
		}
	}
	if free == nil {
		return nil, nil
	}
	q = strings.Clone(q)
	raw, err := c.PrepareContext(ctx, q)
	if err != nil {
		return nil, err
	}
	stmt, ok := raw.(commandStatement)
	if !ok {
		return nil, raw.Close()
	}
	free.text, free.stmt = q, stmt
	return free, nil
}

func (c *commandConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	if q == "ROLLBACK" {
		// Cleanup must still execute even if a statement failed.
		_ = c.clear()
	}
	if len(args) != 0 && (strings.HasPrefix(q, "INSERT ") || strings.HasPrefix(q, "UPDATE ")) {
		p, err := c.lookup(ctx, q, len(args))
		if err != nil {
			return nil, err
		}
		if p != nil {
			result, err := p.stmt.ExecContext(ctx, args)
			if err != nil {
				_ = p.drop()
			}
			return result, err
		}
	}
	return c.physicalConn.ExecContext(ctx, q, args)
}

func (c *commandConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	if !strings.HasPrefix(q, "SELECT ") {
		return c.physicalConn.QueryContext(ctx, q, args)
	}
	p, err := c.lookup(ctx, q, len(args))
	if err != nil {
		return nil, err
	}
	if p == nil {
		return c.physicalConn.QueryContext(ctx, q, args)
	}
	rs, err := p.stmt.QueryContext(ctx, args)
	if err != nil {
		_ = p.drop()
		return nil, err
	}
	p.busy = true
	return &commandRows{Rows: rs, slot: p}, nil
}

type commandRows struct {
	driver.Rows
	slot *statement
}

func (r *commandRows) Close() error {
	err := r.Rows.Close()
	r.slot.busy = false
	if err != nil {
		_ = r.slot.drop()
	}
	return err
}
