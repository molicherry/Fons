package sqlite

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"fons.dev/fons/internal/storage"
)

const migrationDDL = `CREATE TABLE IF NOT EXISTS schema_migrations (
 app_id TEXT NOT NULL,
 source_id TEXT NOT NULL CHECK(length(source_id) BETWEEN 1 AND 255),
 owner TEXT NOT NULL CHECK(length(owner) BETWEEN 1 AND 255),
 migration_id TEXT NOT NULL CHECK(length(migration_id) BETWEEN 1 AND 255),
 checksum TEXT NOT NULL CHECK(length(checksum)=64 AND checksum NOT GLOB '*[^0-9a-f]*'),
 state TEXT NOT NULL CHECK(state IN ('running','applied','failed')),
 host_epoch TEXT NOT NULL CHECK(length(host_epoch) BETWEEN 1 AND 128),
 started_at INTEGER NOT NULL,
 finished_at INTEGER,
 error_code TEXT,
 PRIMARY KEY(app_id,source_id,owner,migration_id),
 CHECK((state='running' AND finished_at IS NULL) OR (state!='running' AND finished_at IS NOT NULL)))`

// BootstrapDDL lets the offline verifier compare ownership and ledger DDL
// as well as all application migrations before writing to a restored file.
func BootstrapDDL() string { return ownershipDDL + ";\n" + migrationDDL }

type migrationRecord struct{ checksum, state string }

// Migrate checks the complete compiled inventory before executing any DDL.
// Applied entries are immutable. All new transactional DDL and ledger updates
// in this batch commit together; failures write a separate diagnostic afterward.
func (s *Store) Migrate(ctx context.Context, epoch string, migrations []storage.Migration) error {
	checksums := make(map[string]string, len(migrations))
	next := map[string]int64{}
	for _, m := range migrations {
		if len(m.Owner) == 0 || len(m.Owner) > 255 || !utf8.ValidString(m.Owner) || strings.ContainsRune(m.Owner, '\x00') || len(m.ID) == 0 || len(m.ID) > 255 || strings.TrimSpace(m.SQL) == "" {
			return fmt.Errorf("%w: invalid migration declaration", storage.ErrMigration)
		}
		for _, c := range m.ID {
			if c < '0' || c > '9' {
				return fmt.Errorf("%w: migration IDs must be decimal sequence numbers", storage.ErrMigration)
			}
		}
		seq, err := strconv.ParseInt(m.ID, 10, 64)
		if err != nil || seq != next[m.Owner]+1 {
			return fmt.Errorf("%w: owner %s has a sequence gap", storage.ErrMigration, m.Owner)
		}
		next[m.Owner] = seq
		key := m.Owner + "\x00" + m.ID
		if _, exists := checksums[key]; exists {
			return fmt.Errorf("%w: duplicate migration", storage.ErrMigration)
		}
		if err := validateSQL(m.SQL, false); err != nil {
			return fmt.Errorf("%w: %v", storage.ErrMigration, err)
		}
		hash := sha256.Sum256([]byte(m.SQL))
		checksums[key] = hex.EncodeToString(hash[:])
	}
	var failed *storage.Migration
	err := s.Write(ctx, epoch, func(ctx context.Context, tx storage.Tx) error {
		if _, err := tx.Exec(ctx, migrationDDL); err != nil {
			return err
		}
		r, err := tx.Query(ctx, "SELECT owner,migration_id,checksum,state FROM schema_migrations WHERE app_id=? AND source_id='primary'", s.AppID())
		if err != nil {
			return err
		}
		recorded := map[string]migrationRecord{}
		for r.Next() {
			var owner, id, checksum, state string
			if err = r.Scan(&owner, &id, &checksum, &state); err != nil {
				_ = r.Close()
				return err
			}
			key := owner + "\x00" + id
			if expected, ok := checksums[key]; !ok || expected != checksum {
				_ = r.Close()
				return fmt.Errorf("%w: unknown migration or checksum mismatch for %s/%s", storage.ErrMigration, owner, id)
			}
			if state == "running" {
				_ = r.Close()
				return fmt.Errorf("%w: unresolved migration %s/%s", storage.ErrMigration, owner, id)
			}
			recorded[key] = migrationRecord{checksum, state}
		}
		if err = r.Err(); err != nil {
			_ = r.Close()
			return err
		}
		_ = r.Close()
		pendingOwner := map[string]bool{}
		for _, m := range migrations {
			key := m.Owner + "\x00" + m.ID
			rec, ok := recorded[key]
			if ok && rec.state == "applied" {
				if pendingOwner[m.Owner] {
					return fmt.Errorf("%w: applied migration follows a gap for %s", storage.ErrMigration, m.Owner)
				}
				continue
			}
			pendingOwner[m.Owner] = true
		}
		for i := range migrations {
			m := migrations[i]
			key := m.Owner + "\x00" + m.ID
			if rec, ok := recorded[key]; ok && rec.state == "applied" {
				continue
			}
			now := time.Now().UnixMilli()
			if _, err = tx.Exec(ctx, m.SQL); err != nil {
				failed = &migrations[i]
				return fmt.Errorf("migration %s/%s: %w", m.Owner, m.ID, err)
			}
			_, err = tx.Exec(ctx, "INSERT INTO schema_migrations(app_id,source_id,owner,migration_id,checksum,state,host_epoch,started_at,finished_at,error_code) VALUES(?,'primary',?,?,?,'applied',?,?,?,NULL) ON CONFLICT(app_id,source_id,owner,migration_id) DO UPDATE SET state='applied',host_epoch=excluded.host_epoch,started_at=excluded.started_at,finished_at=excluded.finished_at,error_code=NULL WHERE schema_migrations.state='failed' AND schema_migrations.checksum=excluded.checksum", s.AppID(), m.Owner, m.ID, checksums[key], epoch, now, time.Now().UnixMilli())
			if err != nil {
				failed = &migrations[i]
				return err
			}
		}
		return nil
	})
	if err != nil && failed != nil {
		// Use an independent bounded cleanup context: a cancelled request must
		// not prevent the rollback diagnostic, nor may this hide the failure.
		diagnostic, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = s.Write(diagnostic, epoch, func(ctx context.Context, tx storage.Tx) error {
			if _, e := tx.Exec(ctx, migrationDDL); e != nil {
				return e
			}
			now := time.Now().UnixMilli()
			m := *failed
			_, e := tx.Exec(ctx, "INSERT INTO schema_migrations(app_id,source_id,owner,migration_id,checksum,state,host_epoch,started_at,finished_at,error_code) VALUES(?,'primary',?,?,?,'failed',?,?,?,'MIGRATION_FAILED') ON CONFLICT(app_id,source_id,owner,migration_id) DO UPDATE SET state='failed',host_epoch=excluded.host_epoch,finished_at=excluded.finished_at,error_code=excluded.error_code WHERE schema_migrations.state!='applied' AND schema_migrations.checksum=excluded.checksum", s.AppID(), m.Owner, m.ID, checksums[m.Owner+"\x00"+m.ID], epoch, now, now)
			return e
		})
	}
	return err
}
