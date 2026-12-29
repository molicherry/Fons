//go:build fons_data

package postgres

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"fons.dev/fons/internal/storage"
)

const migrationDDL = `CREATE TABLE IF NOT EXISTS schema_migrations (
 app_id TEXT NOT NULL, source_id TEXT NOT NULL, owner TEXT NOT NULL, migration_id TEXT NOT NULL,
 checksum TEXT NOT NULL, state TEXT NOT NULL CHECK (state IN ('applied','failed')),
 host_epoch TEXT NOT NULL, started_at BIGINT NOT NULL, finished_at BIGINT NOT NULL, error_code TEXT,
 PRIMARY KEY (app_id,source_id,owner,migration_id)
)`

// Migrations are fixed, private owner inputs. No string is accepted from a
// command, plugin, or network request. PostgreSQL DDL rolls back with its log.
func (s *Store) Migrate(ctx context.Context, epoch string, inventory []storage.Migration) error {
	type key struct{ owner, id string }
	next := map[string]int64{}
	sums := map[key]string{}
	for _, m := range inventory {
		seq, err := strconv.ParseInt(m.ID, 10, 64)
		if err != nil || seq != next[m.Owner]+1 || strings.Trim(m.ID, "0123456789") != "" || len(m.ID) > 255 || len(m.Owner) < 1 || len(m.Owner) > 255 || !utf8.ValidString(m.Owner) || strings.ContainsRune(m.Owner, 0) || strings.TrimSpace(m.SQL) == "" {
			return storage.ErrMigration
		}
		next[m.Owner] = seq
		sums[key{m.Owner, m.ID}] = fmt.Sprintf("%x", sha256.Sum256([]byte(m.SQL)))
		for _, stmt := range strings.Split(m.SQL, ";") {
			tokens := strings.Fields(stmt)
			if len(tokens) == 0 {
				continue
			}
			switch strings.ToUpper(tokens[0]) {
			case "CREATE", "ALTER", "UPDATE", "INSERT", "DELETE", "DROP":
			default:
				return storage.ErrMigration
			}
		}
	}
	source := "primary"
	if s.table == targetTable {
		source = s.own.StorageIdentity
	}
	err := s.run(ctx, epoch, false, false, func(c context.Context, tx *transaction) error {
		var locked bool
		if e := tx.raw.QueryRowContext(c, "SELECT pg_try_advisory_xact_lock($1,2)", int32(lockClass)).Scan(&locked); e != nil {
			return e
		}
		if !locked {
			return ErrOccupied
		}
		if _, e := tx.raw.ExecContext(c, migrationDDL); e != nil {
			return e
		}
		rs, e := tx.raw.QueryContext(c, `SELECT app_id,source_id,owner,migration_id,checksum,state FROM schema_migrations`)
		if e != nil {
			return e
		}
		defer rs.Close()
		seen := map[key]bool{}
		for rs.Next() {
			var app, domain, owner, mid, checksum, state string
			if e = rs.Scan(&app, &domain, &owner, &mid, &checksum, &state); e != nil {
				return e
			}
			k := key{owner, mid}
			if app != s.own.AppID || source != domain || state != "applied" || checksum == "" || sums[k] != checksum {
				return storage.ErrMigration
			}
			seen[k] = true
		}
		if e = rs.Err(); e != nil {
			return e
		}
		pending := map[string]bool{}
		for _, m := range inventory {
			k := key{m.Owner, m.ID}
			if seen[k] {
				if pending[m.Owner] {
					return storage.ErrMigration
				}
				continue
			}
			pending[m.Owner] = true
			start := time.Now().UnixMilli()
			if _, e = tx.raw.ExecContext(c, m.SQL); e != nil {
				return e
			}
			_, e = tx.raw.ExecContext(c, `INSERT INTO schema_migrations(app_id,source_id,owner,migration_id,checksum,state,host_epoch,started_at,finished_at) VALUES($1,$2,$3,$4,$5,'applied',$6,$7,$8)`, s.own.AppID, source, m.Owner, m.ID, sums[k], epoch, start, time.Now().UnixMilli())
			if e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, storage.ErrCommitUnknown) && !errors.Is(err, storage.ErrOwnershipLost) {
		return errors.Join(storage.ErrMigration, err)
	}
	return err
}
