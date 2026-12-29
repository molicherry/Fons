//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package postgres

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb/pgtest"
)

// This isolated owner has one explicitly nontransactional step. There is no
// general-purpose migration command or SQL input in the workspace. The owner
// prepares the running checkpoint atomically with its first schema revision.
const indexStep = "CREATE UNIQUE INDEX CONCURRENTLY invoice_serial ON public.invoice USING btree (serial)"
const indexDefinition = "CREATE UNIQUE INDEX invoice_serial ON public.invoice USING btree (serial)"

func invoiceInventory() []storage.Migration {
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(indexStep)))
	return []storage.Migration{{Owner: "invoice", ID: "1", SQL: `CREATE TABLE invoice(serial bigint, total bigint);
        INSERT INTO invoice VALUES(7,42);
        CREATE TABLE invoice_checkpoint (
            step int PRIMARY KEY CHECK (step=2), storage_id text NOT NULL, owner_id text NOT NULL,
            driver text NOT NULL, checksum text NOT NULL, source_oid oid NOT NULL,
            state text NOT NULL CHECK(state IN ('running','applied','failed')), index_oid oid,
            CHECK((state='applied')=(index_oid IS NOT NULL)));
        INSERT INTO invoice_checkpoint
        SELECT 2,storage_identity,'invoice','postgres','` + digest + `','public.invoice'::regclass,'running',NULL
        FROM fons_ownership WHERE slot=1`}}
}

type invoiceProof struct {
	state         string
	oid, recorded uint32
	valid         bool
}

// Success needs the original table and owner, the exact live index on the
// declared keys, and the same physical object recorded at completion.
func invoiceState(t *testing.T, c *pgx.Conn, s *Store) (p invoiceProof) {
	t.Helper()
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(indexStep)))
	e := c.QueryRow(t.Context(), `SELECT step.state,COALESCE(obj.oid,0),COALESCE(step.index_oid,0),
        COALESCE(idx.indrelid=step.source_oid AND idx.indisvalid AND idx.indisready AND idx.indislive
          AND idx.indisunique AND obj.relpersistence='p' AND pg_get_indexdef(idx.indexrelid)=$1,false)
        FROM invoice_checkpoint step JOIN fons_ownership o ON step.storage_id=o.storage_identity
        LEFT JOIN pg_class obj ON obj.oid=to_regclass('public.invoice_serial')
        LEFT JOIN pg_index idx ON idx.indexrelid=obj.oid
        WHERE step.step=2 AND step.driver='postgres' AND step.owner_id='invoice' AND step.checksum=$2
          AND step.source_oid='public.invoice'::regclass AND o.slot=1 AND o.storage_identity=$3
          AND o.host_epoch=$4 AND o.app_id=$5 AND o.owner_lineage=$6 AND o.owner_term=$7`,
		indexDefinition, hash, s.own.StorageIdentity, s.own.HostEpoch, s.own.AppID, s.own.OwnerLineage, s.own.OwnerTerm).
		Scan(&p.state, &p.oid, &p.recorded, &p.valid)
	if e != nil {
		t.Fatal("invoice migration identity", e)
	}
	return p
}

func (p invoiceProof) ready() bool {
	return p.state == "applied" && p.oid != 0 && p.recorded == p.oid && p.valid
}

// No request or pool writer runs in this fixture. The owner and migration
// advisory locks live on the same session as CREATE INDEX CONCURRENTLY.
func withInvoiceLocks(t *testing.T, s *Store, run func(*pgx.Conn)) {
	t.Helper()
	ctx := t.Context()
	if e := s.Verify(ctx); e != nil {
		t.Fatal(e)
	}
	s.permit <- struct{}{}
	defer func() { <-s.permit }()
	c := s.keeper
	var locked bool
	if e := c.QueryRow(ctx, `SELECT pg_try_advisory_lock($1,2)`, int32(lockClass)).Scan(&locked); e != nil || !locked {
		t.Fatal("invoice migration lock", e)
	}
	run(c)
	if !c.IsClosed() && !s.lost.Load() {
		var ok bool
		if e := c.QueryRow(ctx, `SELECT pg_advisory_unlock($1,2)`, int32(lockClass)).Scan(&ok); e != nil || !ok {
			t.Fatal("invoice migration unlock", e)
		}
	}
}

func TestPostgresOwnerCheckpoint(t *testing.T) {
	for _, mode := range []string{"before", "after", "different", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			dsn := pgtest.Postgres(t)
			owner := primary(t, dsn, true)
			witness := observer(t, dsn)
			if e := owner.Migrate(ctx, owner.own.HostEpoch, invoiceInventory()); e != nil {
				t.Fatal(e)
			}
			var physical uint32
			withInvoiceLocks(t, owner, func(c *pgx.Conn) {
				first := invoiceState(t, witness, owner)
				if first.state != "running" || first.ready() || first.oid != 0 {
					t.Fatal("missing durable running checkpoint")
				}
				var acquired bool
				if e := witness.QueryRow(ctx, "SELECT pg_try_advisory_lock($1,2)", int32(lockClass)).Scan(&acquired); e != nil || acquired {
					t.Fatal("competing index migrator", e)
				}
				switch mode {
				case "after":
					if _, e := c.Exec(ctx, indexStep); e != nil {
						t.Fatal(e)
					}
				case "different":
					if _, e := c.Exec(ctx, "CREATE UNIQUE INDEX CONCURRENTLY invoice_serial ON public.invoice (total)"); e != nil {
						t.Fatal(e)
					}
				case "invalid":
					if _, e := c.Exec(ctx, "INSERT INTO invoice VALUES(7,99)"); e != nil {
						t.Fatal(e)
					}
					_, e := c.Exec(ctx, indexStep)
					var cause *pgconn.PgError
					if !errors.As(e, &cause) || cause.Code != "23505" {
						t.Fatal("expected duplicate-key interruption", e)
					}
				}
				step := invoiceState(t, witness, owner)
				physical = step.oid
				if step.ready() || (physical == 0) != (mode == "before") || step.valid != (mode == "after") {
					t.Fatal("unexpected pre-cut state", step)
				}
				// Cut the connection before the checkpoint can become applied.
				terminate(t, witness, c.PgConn().PID())
				if e := c.Ping(ctx); e == nil {
					t.Fatal("terminated keeper remained usable")
				}
			})
			awaitRelease(t, witness)
			if !errors.Is(owner.Verify(ctx), storage.ErrOwnershipLost) {
				t.Fatal("keeper loss not detected")
			}
			if e := owner.Close(); e != nil {
				t.Fatal(e)
			}
			restarted := primary(t, dsn, false)
			if restarted.own.HostEpoch == owner.own.HostEpoch {
				t.Fatal("same epoch")
			}
			if e := restarted.Migrate(ctx, restarted.own.HostEpoch, invoiceInventory()); e != nil {
				t.Fatal(e)
			}
			if p := invoiceState(t, witness, restarted); p.ready() || p.state != "running" || p.oid != physical {
				t.Fatal("unresolved checkpoint became ready", p)
			}
			withInvoiceLocks(t, restarted, func(c *pgx.Conn) {
				p := invoiceState(t, c, restarted)
				if p.state != "running" {
					t.Fatal(p)
				}
				if p.oid == 0 {
					if _, e := c.Exec(ctx, indexStep); e != nil {
						t.Fatal(e)
					}
					p = invoiceState(t, c, restarted)
				}
				state := "failed"
				var oid any
				if p.valid && p.oid != 0 {
					state, oid = "applied", p.oid
				}
				result, e := c.Exec(ctx, `UPDATE invoice_checkpoint SET state=$1,index_oid=$2
                    WHERE step=2 AND state='running' AND source_oid='public.invoice'::regclass`, state, oid)
				if e != nil || result.RowsAffected() != 1 {
					t.Fatal("checkpoint", e)
				}
			})
			p := invoiceState(t, witness, restarted)
			if p.ready() != (mode == "before" || mode == "after") || physical != 0 && p.oid != physical ||
				!p.ready() && p.state != "failed" {
				t.Fatal("incorrect reconciliation", p)
			}
			if p.ready() {
				// Replacing an already recorded object, even with identical
				// text, requires new evidence for this declared step.
				if _, e := witness.Exec(ctx, "DROP INDEX public.invoice_serial"); e != nil {
					t.Fatal(e)
				}
				if _, e := witness.Exec(ctx, indexStep); e != nil {
					t.Fatal(e)
				}
				if again := invoiceState(t, witness, restarted); !again.valid || again.ready() {
					t.Fatal("index substitution", again)
				}
			}
			t.Logf("A11-01 concurrent index %s: persisted running, new epoch, reconciled %s, ready=%t", mode, p.state, p.ready())
		})
	}
}
