//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package sqlite

import (
	"context"
	"database/sql"
	"fons.dev/fons/internal/storage"
	"maps"
	modern "modernc.org/sqlite"
)

// OfflineReceiptProjection projects two fixed, caller-selected fields for
// a read-only join to an owner's recovery inventory.
const OfflineReceiptProjection = `SELECT *, json_extract(target_scope_json,'$.'||$1) AS target_key,
	json_extract(result_json,'$.'||$2) AS result_version FROM fons_command_receipts`

// Reserve the writer for the entire joint cut. A distinct read connection
// performs the online backup, so it sees committed WAL pages but cannot
// accidentally include an in-progress write from the guard.
func Offline(ctx context.Context, path string, ms []storage.Migration, target bool) (*storage.OfflineSQL, error) {
	u := FileURL(path)
	q := u.Query()
	q.Set("mode", "rw")
	for _, p := range []string{"foreign_keys(1)", "trusted_schema(0)", "synchronous(FULL)", "busy_timeout(50)"} {
		q.Add("_pragma", p)
	}
	if target {
		q.Add("_pragma", "journal_mode(DELETE)")
	}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(2)
	s := &storage.OfflineSQL{DB: db}
	ok := false
	defer func() {
		if !ok {
			s.Close()
		}
	}()
	if s.Conn, err = db.Conn(ctx); err != nil {
		return nil, err
	}
	if _, err = s.Conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return nil, err
	}
	if err = checkImage(ctx, s.Conn, ms); err != nil {
		return nil, err
	}
	if err = s.Conn.QueryRowContext(ctx, "SELECT sqlite_version()").Scan(&s.Service); err != nil {
		return nil, err
	}
	s.Check = func(c context.Context) error { return s.Conn.PingContext(c) }
	s.Snapshot = func(c context.Context) ([]byte, error) {
		reader, e := db.Conn(c)
		if e != nil {
			return nil, e
		}
		defer reader.Close()
		var data []byte
		e = reader.Raw(func(src any) error {
			b, e := src.(interface {
				NewBackup(string) (*modern.Backup, error)
			}).NewBackup(":memory:")
			if e != nil {
				return e
			}
			for {
				if e = c.Err(); e != nil {
					_ = b.Finish()
					return e
				}
				more, err := b.Step(128)
				if err != nil {
					_ = b.Finish()
					return err
				}
				if !more {
					break
				}
			}
			copy, e := b.Commit()
			if e != nil {
				return e
			}
			defer copy.Close()
			data, e = copy.(interface{ Serialize() ([]byte, error) }).Serialize()
			return e
		})
		if e != nil {
			return nil, e
		}
		if len(data) > storage.MaxSnapshot {
			return nil, storage.ErrSnapshotLimit
		}
		return data, nil
	}
	s.StableSnapshot = s.Snapshot
	ok = true
	return s, nil
}

// InspectSnapshot operates entirely in memory. No sidecar or file on the
// source or target can affect the bytes that were authenticated.
func InspectSnapshot(ctx context.Context, data []byte, ms []storage.Migration, inspect func(*sql.Conn) error) error {
	if len(data) < 100 || len(data) > storage.MaxSnapshot || string(data[:16]) != "SQLite format 3\x00" {
		return storage.ErrMigration
	}
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return err
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	// SQLite's in-memory reader cannot open WAL journal mode.
	view := append([]byte(nil), data...)
	view[18], view[19] = 1, 1
	if err = conn.Raw(func(driver any) error { return driver.(interface{ Deserialize([]byte) error }).Deserialize(view) }); err != nil {
		return err
	}
	if _, err = conn.ExecContext(ctx, "PRAGMA query_only=1; PRAGMA trusted_schema=0;"); err != nil {
		return err
	}
	if err = checkImage(ctx, conn, ms); err != nil {
		return err
	}
	return inspect(conn)
}

func checkImage(ctx context.Context, c *sql.Conn, ms []storage.Migration) error {
	var size int64
	if err := c.QueryRowContext(ctx, "SELECT (SELECT page_count FROM pragma_page_count)*(SELECT page_size FROM pragma_page_size)").Scan(&size); err != nil {
		return err
	}
	if size <= 0 || size > storage.MaxSnapshot {
		return storage.ErrSnapshotLimit
	}
	expected, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return err
	}
	defer expected.Close()
	expected.SetMaxOpenConns(1)
	if _, err = expected.ExecContext(ctx, BootstrapDDL()); err != nil {
		return err
	}
	for _, m := range ms {
		if _, err = expected.ExecContext(ctx, m.SQL); err != nil {
			return err
		}
	}
	schema := func(q interface {
		QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	}) (map[string]string, error) {
		rows, err := q.QueryContext(ctx, `SELECT type,name,sql FROM sqlite_schema WHERE name NOT GLOB 'sqlite_*' LIMIT 257`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		objects := map[string]string{}
		for rows.Next() {
			var kind, name, text string
			if err = rows.Scan(&kind, &name, &text); err != nil {
				return nil, err
			}
			objects[kind+"."+name] = text
		}
		return objects, rows.Err()
	}
	want, err := schema(expected)
	if err != nil {
		return err
	}
	got, err := schema(c)
	if err != nil {
		return err
	}
	if len(want) > 256 || !maps.Equal(got, want) {
		return storage.ErrMigration
	}
	var result string
	var bad bool
	if err = c.QueryRowContext(ctx, `PRAGMA integrity_check(1)`).Scan(&result); err != nil || result != "ok" {
		return storage.ErrMigration
	}
	if err = c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_foreign_key_check)`).Scan(&bad); err != nil || bad {
		return storage.ErrMigration
	}
	return nil
}
