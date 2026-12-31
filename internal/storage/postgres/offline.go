//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package postgres

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"fons.dev/fons/internal/storage"
)

// OfflineReceiptProjection has the same result columns as the SQLite
// projection. Field names are bound values, never SQL identifiers.
const OfflineReceiptProjection = `SELECT *, target_scope_json::json->>$1::text AS target_key,
	result_json::json->>$2::text AS result_version FROM fons_command_receipts`

// The archive only transports COPY text. All statements, table names and
// dependency ordering come from the same private inventory as the live Host.
type offlineLayout struct {
	ddl    string
	tables []string
}

var declaration = regexp.MustCompile(`(?i)\bCREATE TABLE (?:IF NOT EXISTS )?([a-z_][a-z_0-9]*)\s*\(`)

func layout(primary bool, ms []storage.Migration) offlineLayout {
	table := targetTable
	if primary {
		table = primaryTable
	}
	var b strings.Builder
	b.WriteString("CREATE TABLE " + table + ownershipDDL + ";\n" + migrationDDL + ";\n")
	for _, m := range ms {
		b.WriteString(m.SQL + ";\n")
	}
	l := offlineLayout{ddl: b.String()}
	for _, match := range declaration.FindAllStringSubmatch(l.ddl, -1) {
		l.tables = append(l.tables, match[1])
	}
	return l
}

// Offline holds both advisory slots and all managed tables until the entire
// application cut is published or abandoned. Restore accepts only a new,
// empty public schema. No source ever executes a statement from a snapshot.
func Offline(ctx context.Context, dsn string, primary bool, ms []storage.Migration, restore []byte, previousPID int32) (_ *storage.OfflineSQL, failure error) {
	if dsn == "" {
		return nil, ErrIdentity
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, ErrIdentity
	}
	cfg.ConnectTimeout = 3 * time.Second
	cfg.RuntimeParams["search_path"] = "pg_catalog,public,pg_temp"
	cfg.RuntimeParams["application_name"] = "fons-recovery"
	cfg.RuntimeParams["statement_timeout"] = "30000"
	cfg.RuntimeParams["lock_timeout"] = "1000"
	cfg.RuntimeParams["idle_in_transaction_session_timeout"] = "180000"
	cfg.RuntimeParams["synchronous_commit"] = "on"
	cfg.RuntimeParams["client_encoding"] = "UTF8"
	cfg.DefaultQueryExecMode = pgx.QueryExecModeExec
	s := &storage.OfflineSQL{DB: stdlib.OpenDB(*cfg)}
	ok := false
	defer func() {
		if !ok {
			s.End(&failure)
		}
	}()
	s.DB.SetMaxOpenConns(1)
	if s.Conn, err = s.DB.Conn(ctx); err != nil {
		return nil, errors.Join(err, storage.ErrOfflineSession)
	}
	c := s.Conn
	s.Disconnected = func() bool {
		closed := false
		err := c.Raw(func(raw any) error {
			closed = raw.(*stdlib.Conn).Conn().IsClosed()
			return nil
		})
		return closed || errors.Is(err, sql.ErrConnDone) || errors.Is(err, driver.ErrBadConn)
	}
	var version int
	var encoding string
	if err = c.QueryRowContext(ctx, `SELECT current_setting('server_version_num')::int,current_setting('server_encoding'),current_setting('server_version'),pg_backend_pid()`).Scan(&version, &encoding, &s.Service, &s.BackendPID); err != nil {
		return nil, err
	}
	s.Service = strings.Fields(s.Service)[0]
	if version < 160000 || encoding != "UTF8" {
		return nil, storage.ErrMigration
	}
	if _, err = c.ExecContext(ctx, "BEGIN"); err != nil {
		return nil, err
	}
	var locked bool
	if err = c.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock($1,1) AND pg_try_advisory_xact_lock($1,2)", int32(lockClass)).Scan(&locked); err != nil {
		return nil, err
	}
	if !locked {
		return nil, ErrOccupied
	}
	s.Check = func(ctx context.Context) error { return checkIsolation(ctx, c, 0) }
	if err = checkIsolation(ctx, c, previousPID); err != nil {
		return nil, err
	}
	l := layout(primary, ms)
	if restore != nil {
		if err = l.load(ctx, c, restore); err != nil {
			return nil, err
		}
	} else {
		var names []string
		for _, t := range l.tables {
			names = append(names, "public."+t)
		}
		if _, err = c.ExecContext(ctx, "LOCK TABLE "+strings.Join(names, ",")+" IN ACCESS EXCLUSIVE MODE NOWAIT"); err != nil {
			return nil, err
		}
		if err = l.validate(ctx, c); err != nil {
			return nil, err
		}
		s.Snapshot = func(ctx context.Context) ([]byte, error) { return l.snapshot(ctx, c, false) }
		s.StableSnapshot = func(ctx context.Context) ([]byte, error) { return l.snapshot(ctx, c, true) }
	}
	ok = true
	return s, nil
}

// A closed client can still be visible while PostgreSQL processes Terminate.
// The PID is a hint to wait, never permission to ignore a client. Only a
// fresh readback after this job's own COMMIT carries a non-zero PID.
func checkIsolation(ctx context.Context, c *sql.Conn, previousPID int32) error {
	check := func(ctx context.Context) (bool, error) {
		if _, err := c.ExecContext(ctx, "SELECT pg_stat_clear_snapshot()"); err != nil {
			return false, err
		}
		var clear, previous, reserved bool
		err := c.QueryRowContext(ctx, `SELECT count(*)=0, count(*)=1 AND min(pid)=$2,
          NOT EXISTS(SELECT 1 FROM pg_prepared_xacts WHERE database=current_database())
          AND (SELECT COUNT(*) FROM pg_locks WHERE pid=pg_backend_pid() AND locktype='advisory' AND classid=$1 AND objid IN (1,2) AND objsubid=2 AND granted)=2
          FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid()
          AND COALESCE(backend_type,'client backend')='client backend'`, int64(lockClass), previousPID).Scan(&clear, &previous, &reserved)
		if err != nil {
			return false, err
		}
		departing := previousPID != 0 && previous
		if !reserved || (!clear && !departing) {
			return false, ErrOccupied
		}
		return clear, nil
	}
	if clear, err := check(ctx); clear || err != nil {
		return err
	}

	wait, cancel := context.WithTimeoutCause(ctx, time.Second, ErrOccupied)
	defer cancel()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-wait.Done():
			return context.Cause(wait)
		case <-tick.C:
			clear, err := check(wait)
			if wait.Err() != nil {
				return context.Cause(wait)
			}
			if clear || err != nil {
				return err
			}
		}
	}
}

// Build the expected schema only in this session's temporary namespace.
// Comparing the live catalog catches changed checks, missing indexes and
// injected objects even if schema_migrations still has the original digest.
func (l offlineLayout) validate(ctx context.Context, c *sql.Conn) error {
	actual, err := catalog(ctx, c, "public")
	if err != nil {
		return err
	}
	if _, err = c.ExecContext(ctx, "SET LOCAL search_path=pg_temp,pg_catalog;"+strings.ReplaceAll(l.ddl, "CREATE TABLE ", "CREATE TEMP TABLE ")); err != nil {
		return err
	}
	expected, err := catalog(ctx, c, "pg_temp")
	if err != nil {
		return err
	}
	if _, err = c.ExecContext(ctx, "SET LOCAL search_path=pg_catalog,public,pg_temp"); err != nil {
		return err
	}
	if !slices.Equal(actual, expected) {
		return storage.ErrMigration
	}
	return nil
}

func catalog(ctx context.Context, c *sql.Conn, schema string) ([]string, error) {
	// Exclude generated names of internal FK enforcement triggers. User
	// triggers, rules and row security would affect a logical copy.
	rows, e := c.QueryContext(ctx, `WITH ns AS (
      SELECT oid,nspname FROM pg_namespace WHERE oid=CASE WHEN $1::text='pg_temp' THEN pg_my_temp_schema() ELSE 'public'::regnamespace::oid END
    ), rel AS (SELECT r.*,nspname FROM pg_class r JOIN ns ON r.relnamespace=ns.oid)
    SELECT concat_ws('|','relation',relname,relkind,relrowsecurity,relforcerowsecurity,relhasrules,
        CASE WHEN relkind='i' THEN replace(pg_get_indexdef(oid),' ON '||$1::text||'.',' ON ') END) FROM rel
    UNION ALL SELECT concat_ws('|','column',r.relname,a.attnum,a.attname,format_type(a.atttypid,a.atttypmod),
        a.attnotnull,a.attidentity,a.attgenerated,a.attisdropped,a.attcollation::regcollation,pg_get_expr(d.adbin,d.adrelid))
        FROM rel r JOIN pg_attribute a ON a.attrelid=r.oid AND a.attnum>0
        LEFT JOIN pg_attrdef d ON d.adrelid=a.attrelid AND d.adnum=a.attnum WHERE r.relkind='r'
    UNION ALL SELECT concat_ws('|','constraint',r.relname,k.conname,k.convalidated,pg_get_constraintdef(k.oid))
        FROM pg_constraint k JOIN rel r ON k.conrelid=r.oid
    UNION ALL SELECT concat_ws('|','trigger',r.relname,t.tgname) FROM rel r JOIN pg_trigger t ON t.tgrelid=r.oid WHERE NOT t.tgisinternal OR t.tgenabled<>'O'
    LIMIT 2049`, schema)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var result []string
	for rows.Next() {
		var v string
		if e = rows.Scan(&v); e != nil {
			return nil, e
		}
		result = append(result, v)
	}
	if len(result) > 2048 {
		return nil, storage.ErrMigration
	}
	slices.Sort(result)
	return result, rows.Err()
}

type boundedArchive struct{ bytes.Buffer }

func (b *boundedArchive) Write(v []byte) (int, error) {
	if len(v) > storage.MaxSnapshot-b.Len() {
		return 0, storage.ErrSnapshotLimit
	}
	return b.Buffer.Write(v)
}
func (l offlineLayout) snapshot(ctx context.Context, c *sql.Conn, stable bool) ([]byte, error) {
	var b boundedArchive
	output := zip.NewWriter(&b)
	err := c.Raw(func(driver any) error {
		pg := driver.(*stdlib.Conn).Conn().PgConn()
		for _, t := range l.tables {
			w, e := output.CreateHeader(&zip.FileHeader{Name: t, Method: zip.Store})
			if e != nil {
				return e
			}
			source := "public." + t
			if stable {
				// Heap scan order may change between two reads of identical rows.
				// Only sort the private target copy when producing its local proof.
				source = "(SELECT v.* FROM " + source + ` AS v ORDER BY v::text COLLATE "C")`
			}
			if _, e = pg.CopyTo(ctx, w, "COPY "+source+" TO STDOUT WITH (FORMAT text)"); e != nil {
				return e
			}
		}
		return output.Close()
	})
	if err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func InspectSnapshot(ctx context.Context, data []byte, primary bool, ms []storage.Migration) error {
	return layout(primary, ms).read(ctx, data, func(_ string, r io.Reader) error { _, err := io.Copy(io.Discard, r); return err })
}

func (l offlineLayout) read(ctx context.Context, data []byte, consume func(string, io.Reader) error) error {
	if len(data) > storage.MaxSnapshot {
		return storage.ErrSnapshotLimit
	}
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(r.File) != len(l.tables) {
		return storage.ErrMigration
	}
	left := uint64(storage.MaxSnapshot)
	for i, f := range r.File {
		if err = ctx.Err(); err != nil {
			return err
		}
		if f.Name != l.tables[i] || f.Method != zip.Store || f.UncompressedSize64 != f.CompressedSize64 || f.UncompressedSize64 > left {
			return storage.ErrMigration
		}
		left -= f.UncompressedSize64
		input, e := f.Open()
		if e != nil {
			return e
		}
		e = consume(l.tables[i], input)
		if closeErr := input.Close(); e == nil {
			e = closeErr
		}
		if e != nil {
			return e
		}
	}
	return nil
}
func (l offlineLayout) load(ctx context.Context, c *sql.Conn, data []byte) error {
	var empty bool
	if err := c.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM pg_class WHERE relnamespace='public'::regnamespace)
     AND NOT EXISTS(SELECT 1 FROM pg_proc WHERE pronamespace='public'::regnamespace)
     AND NOT EXISTS(SELECT 1 FROM pg_type WHERE typnamespace='public'::regnamespace)`).Scan(&empty); err != nil {
		return err
	}
	if !empty {
		return ErrOccupied
	}
	if _, err := c.ExecContext(ctx, "SET LOCAL search_path=public,pg_temp;"+l.ddl); err != nil {
		return err
	}
	// The compiled migrations seed capacity counters. Replace the initial
	// rows, retaining all checks and FK enforcement during COPY.
	for _, t := range slices.Backward(l.tables) {
		if _, err := c.ExecContext(ctx, "DELETE FROM public."+t); err != nil {
			return err
		}
	}
	return c.Raw(func(driver any) error {
		pg := driver.(*stdlib.Conn).Conn().PgConn()
		return l.read(ctx, data, func(table string, r io.Reader) error {
			_, err := pg.CopyFrom(ctx, r, "COPY public."+table+" FROM STDIN WITH (FORMAT text)")
			return err
		})
	})
}
