//go:build fons_data

// Package postgres implements the Fons single-application PostgreSQL slot.
// The primary's advisory lock is held by a dedicated session. Business pools
// never acquire that lock, or infer ownership from an automatic reconnect.
package postgres

import (
	"context"
	"crypto/rand"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"fons.dev/fons/internal/storage"
)

const (
	lockClass      = 0x464f4e53
	primaryTable   = "fons_ownership"
	targetTable    = "source_ownership"
	maxConnections = 8
)

var (
	ErrOccupied = errors.New("postgres application slot occupied")
	ErrIdentity = errors.New("postgres dataset identity mismatch")
)

// This statement is private to the session that owns the advisory lock.
// Only the statement is reusable. Each probe still reads the current locks.
const ownershipProbe = `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE locktype='advisory' AND pid=pg_backend_pid() AND classid=$1 AND objid=1 AND objsubid=2 AND granted AND mode='ExclusiveLock')`

type Store struct {
	db            *sql.DB
	own           storage.Ownership
	table         string
	keeper        *pgx.Conn
	permit        chan struct{}
	initialReads  chan struct{}
	probes        atomic.Uint64
	receipts      atomic.Uint32
	commitHistory atomic.Uint32
	seeded        atomic.Bool
	lost          atomic.Bool
	stopped       chan struct{}
	done          chan struct{}
	once          sync.Once
}

var _ storage.Database = (*Store)(nil)

func id() string { var b [16]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func validID(s string) bool {
	_, err := hex.DecodeString(s)
	return err == nil && len(s) == 32 && strings.ToLower(s) == s
}

func (s *Store) AppID() string                { return s.own.AppID }
func (s *Store) Ownership() storage.Ownership { return s.own }

func OpenPrimary(ctx context.Context, dsn, app, expected string, initialize bool) (*Store, error) {
	return open(ctx, dsn, storage.Ownership{AppID: app}, expected, initialize, true, nil)
}

// OpenBoundPrimary fences an isolated restore from the original branch before
// a takeover can change either database. Physical IDs survive restoration.
func OpenBoundPrimary(ctx context.Context, dsn, app, expected, lineage string, initialize bool, marker storage.Migration) (*Store, error) {
	if lineage != "" && (initialize || !validID(lineage)) || !initialize && !validID(expected) || marker.Owner == "" || marker.ID == "" {
		return nil, ErrIdentity
	}
	return open(ctx, dsn, storage.Ownership{AppID: app, OwnerLineage: lineage}, expected, initialize, true, &marker)
}
func OpenSource(ctx context.Context, dsn string, owner storage.Ownership, expected string, initialize bool) (*Store, error) {
	if !validID(owner.OwnerLineage) || !validID(owner.HostEpoch) || owner.OwnerTerm < 1 || (!initialize && !validID(expected)) {
		return nil, ErrIdentity
	}
	return open(ctx, dsn, owner, expected, initialize, false, nil)
}
func open(ctx context.Context, dsn string, own storage.Ownership, expected string, initialize, primary bool, marker *storage.Migration) (*Store, error) {
	if dsn == "" || own.AppID == "" || len(own.AppID) > 255 || expected != "" && !validID(expected) {
		return nil, ErrIdentity
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, ErrIdentity
	}
	cfg.ConnectTimeout = 3 * time.Second
	cfg.RuntimeParams["search_path"] = "public"
	cfg.RuntimeParams["application_name"] = "fons"
	cfg.RuntimeParams["statement_timeout"] = "3000"
	cfg.RuntimeParams["idle_in_transaction_session_timeout"] = "10000"
	cfg.RuntimeParams["synchronous_commit"] = "on"
	cfg.DefaultQueryExecMode = pgx.QueryExecModeExec
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	keeper, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	retained := false
	defer func() {
		if !retained {
			closeSession(keeper)
		}
	}()
	// Both primary and business receipt tables use SQL/JSON predicates.
	// Fail before the first advisory lock or durable ownership change.
	var version int32
	var encoding string
	if err = keeper.QueryRow(ctx, `SELECT current_setting('server_version_num')::int4,current_setting('server_encoding')`).Scan(&version, &encoding); err != nil {
		return nil, err
	}
	if version < 160000 || encoding != "UTF8" {
		return nil, storage.ErrMigration
	}
	table := targetTable
	if primary {
		table = primaryTable
		if cfg.StatementCacheCapacity > 0 {
			// Prepare by SQL text so both modes execute the same QueryRow.
			if _, err = keeper.Prepare(ctx, ownershipProbe, ownershipProbe); err != nil {
				return nil, err
			}
		}
		var locked bool
		if err = keeper.QueryRow(ctx, `SELECT pg_try_advisory_lock($1,1)`, int32(lockClass)).Scan(&locked); err != nil {
			return nil, err
		}
		if !locked {
			return nil, ErrOccupied
		}
	}
	next, err := takeover(ctx, keeper, table, own, expected, initialize, marker)
	if err != nil {
		return nil, err
	}
	// The keeper above uses explicit execution. Only fresh application
	// connections cache the bounded set of parameterized repository calls.
	pool := cfg.Copy()
	if pool.StatementCacheCapacity > 0 {
		pool.StatementCacheCapacity = min(pool.StatementCacheCapacity, 128)
		pool.DefaultQueryExecMode = pgx.QueryExecModeCacheStatement
	}
	s := &Store{db: sql.OpenDB(applicationConnector{stdlib.GetConnector(*pool)}), own: next, table: table, permit: make(chan struct{}, 1), initialReads: make(chan struct{}, maxConnections-1), stopped: make(chan struct{}), done: make(chan struct{})}
	s.db.SetMaxOpenConns(maxConnections)
	s.db.SetMaxIdleConns(maxConnections)
	if primary {
		s.keeper = keeper
		retained = true
		go s.watch()
	} else {
		close(s.done)
	}
	if err = s.Verify(ctx); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

// pgx can close a connection on statement cancellation without returning
// driver.ErrBadConn. Check it on return, before database/sql hands it
// directly to a waiting caller. Keep the pgx checkout checks as well.
type applicationConnector struct{ driver.Connector }

type applicationConn struct{ *stdlib.Conn }

func (p applicationConnector) Connect(ctx context.Context) (driver.Conn, error) {
	raw, err := p.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &applicationConn{raw.(*stdlib.Conn)}, nil
}

func (c *applicationConn) IsValid() bool {
	pg := c.Conn.Conn().PgConn()
	return !pg.IsClosed() && !pg.IsBusy() && pg.TxStatus() == 'I'
}

func closeSession(conn *pgx.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = conn.Close(ctx)
}

const ownershipColumns = "app_id,storage_identity,owner_lineage,owner_term,host_epoch"
const ownershipDDL = ` (
 slot BIGINT PRIMARY KEY CHECK (slot=1),
 app_id TEXT NOT NULL UNIQUE,
 storage_identity TEXT NOT NULL UNIQUE CHECK (storage_identity ~ '^[a-f0-9]{32}$'),
 owner_lineage TEXT NOT NULL CHECK (owner_lineage ~ '^[a-f0-9]{32}$'),
 owner_term BIGINT NOT NULL CHECK (owner_term>0),
 host_epoch TEXT NOT NULL CHECK (host_epoch ~ '^[a-f0-9]{32}$'),
 changed_at BIGINT NOT NULL,
 format_version INTEGER NOT NULL DEFAULT 1 CHECK (format_version=1)
)`

func scanOwner(row storage.Row) (o storage.Ownership, err error) {
	err = row.Scan(&o.AppID, &o.StorageIdentity, &o.OwnerLineage, &o.OwnerTerm, &o.HostEpoch)
	return
}

// Takeover runs on the session that acquired the instance lock. Killing just
// that session before COMMIT cannot leave a detached pool transaction behind.
func takeover(ctx context.Context, c *pgx.Conn, table string, owner storage.Ownership, expected string, init bool, marker *storage.Migration) (storage.Ownership, error) {
	tx, err := c.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return owner, err
	}
	defer tx.Rollback(context.Background())
	// The client may disappear while the server is blocked. Give the
	// ownership row a server-side timeout within the client's deadline.
	lockTimeout := 2 * time.Second
	if deadline, ok := ctx.Deadline(); ok {
		lockTimeout = max(time.Millisecond, min(lockTimeout, time.Until(deadline)-15*time.Millisecond)).Truncate(time.Millisecond)
	}
	if _, err = tx.Exec(ctx, `SELECT set_config('lock_timeout',$1,true)`, lockTimeout.String()); err != nil {
		return owner, err
	}
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1,2)`, int32(lockClass)); err != nil {
		return owner, err
	}
	var exists, other bool
	opposite := primaryTable
	if table == primaryTable {
		opposite = targetTable
	}
	if err = tx.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL,to_regclass($2) IS NOT NULL`, "public."+table, "public."+opposite).Scan(&exists, &other); err != nil {
		return owner, err
	}
	if other {
		return owner, ErrIdentity
	}
	if !exists {
		if !init || table == primaryTable && expected != "" {
			return owner, ErrIdentity
		}
		var used bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_class WHERE relnamespace='public'::regnamespace AND relkind IN ('r','v','p','m','f'))`).Scan(&used); err != nil {
			return owner, err
		}
		if used {
			return owner, ErrIdentity
		}
		if _, err = tx.Exec(ctx, "CREATE TABLE "+table+ownershipDDL); err != nil {
			return owner, err
		}
		owner.StorageIdentity = expected
		if expected == "" {
			owner.StorageIdentity = id()
		}
		if table == primaryTable {
			owner.OwnerLineage = id()
			owner.OwnerTerm = 1
			owner.HostEpoch = id()
		}
		_, err = tx.Exec(ctx, "INSERT INTO "+table+"(slot,"+ownershipColumns+",changed_at) VALUES(1,$1,$2,$3,$4,$5,$6)", owner.AppID, owner.StorageIdentity, owner.OwnerLineage, owner.OwnerTerm, owner.HostEpoch, time.Now().UnixMilli())
		if err != nil {
			return owner, err
		}
	} else {
		current, e := scanOwner(tx.QueryRow(ctx, "SELECT "+ownershipColumns+" FROM "+table+" WHERE slot=1 AND format_version=1 FOR UPDATE"))
		if e != nil {
			return owner, e
		}
		if marker != nil {
			if init || owner.OwnerLineage != "" && owner.OwnerLineage != current.OwnerLineage {
				return owner, ErrIdentity
			}
			stmt, args := storage.BranchCheck(owner.AppID, *marker, owner.OwnerLineage != "")
			var ok bool
			if e = tx.QueryRow(ctx, stmt, args...).Scan(&ok); e != nil || !ok {
				return owner, ErrIdentity
			}
		}
		if owner.AppID != current.AppID || (expected != "" && expected != current.StorageIdentity) || (table == targetTable && expected == "") {
			return owner, ErrIdentity
		}
		owner.StorageIdentity = current.StorageIdentity
		if table == primaryTable {
			if current.OwnerTerm == math.MaxInt64 {
				return owner, storage.ErrOwnershipLost
			}
			owner.OwnerLineage = current.OwnerLineage
			owner.OwnerTerm = current.OwnerTerm + 1
			owner.HostEpoch = id()
		} else if current.OwnerLineage != owner.OwnerLineage {
			return owner, ErrIdentity
		} else if owner.OwnerTerm < current.OwnerTerm || owner.OwnerTerm == current.OwnerTerm && owner.HostEpoch != current.HostEpoch {
			return owner, storage.ErrOwnershipLost
		}
		if current != owner {
			if _, err = tx.Exec(ctx, "UPDATE "+table+" SET owner_term=$1,host_epoch=$2,changed_at=$3 WHERE slot=1", owner.OwnerTerm, owner.HostEpoch, time.Now().UnixMilli()); err != nil {
				return owner, err
			}
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return owner, errors.Join(storage.ErrCommitUnknown, err)
	}
	return owner, nil
}

func (s *Store) watch() {
	defer close(s.done)
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-s.stopped:
			return
		case <-t.C:
			if s.Verify(context.Background()) != nil {
				return
			}
		}
	}
}

// Verify checks the actual reserved lock, including an explicit unlock of
// a still-connected session. Client cancellation cannot kill the lock owner.
func (s *Store) Verify(ctx context.Context) error {
	if s.lost.Load() {
		return storage.ErrOwnershipLost
	}
	if s.keeper == nil {
		return ctx.Err()
	}
	// Only a probe started after this sample can cover this caller. A
	// caller arriving during a probe must wait for a subsequent one.
	before := s.probes.Load()
	select {
	case s.permit <- struct{}{}:
		defer func() { <-s.permit }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if s.lost.Load() {
		return storage.ErrOwnershipLost
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// A failed probe sets lost before releasing the permit. A changed
	// counter with the permit held therefore proves a fresh success.
	if before != s.probes.Load() {
		return nil
	}
	s.probes.Add(1)
	probe, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var ok bool
	err := s.keeper.QueryRow(probe, ownershipProbe, uint32(lockClass)).Scan(&ok)
	if err != nil || !ok || s.lost.Load() {
		s.lost.Store(true)
		return storage.ErrOwnershipLost
	}
	return ctx.Err()
}

func (s *Store) Close() error {
	var err error
	s.once.Do(func() {
		lost := s.lost.Swap(true)
		close(s.stopped)
		<-s.done
		err = s.db.Close()
		if s.keeper != nil {
			s.permit <- struct{}{}
			// A TCP close can complete before the server releases its advisory
			// lock. Confirm a clean release before the next local startup.
			if !lost && !s.keeper.IsClosed() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				var released bool
				e := s.keeper.QueryRow(ctx, `SELECT pg_advisory_unlock($1,1)`, int32(lockClass)).Scan(&released)
				cancel()
				if e != nil || !released {
					err = errors.Join(err, storage.ErrOwnershipLost)
				}
			}
			closeSession(s.keeper)
			<-s.permit
		}
	})
	return err
}
