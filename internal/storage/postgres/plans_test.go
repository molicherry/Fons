//go:build fons_data

package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb/pgtest"
)

const receiptSeries = `INSERT INTO fons_command_receipts
 SELECT 'app','command','scope',lpad(i::text,79,'0'),i,repeat('0',32),'1',repeat('0',64),
 '{}','succeeded','1',json_build_object('value',repeat('x',1024))::text,NULL,
 repeat('y',32),repeat('m',32),i,i+1000 FROM generate_series(?::int,?::int) i`

func initialReceipts(t *testing.T, dsn string) *Store {
	t.Helper()
	s := primary(t, dsn, true)
	ctx := t.Context()
	epoch := s.own.HostEpoch
	if err := s.Migrate(ctx, epoch, []storage.Migration{Receipts()}); err != nil {
		t.Fatal(err)
	}
	// Keep the timing of automatic maintenance out of this disposable fixture.
	if _, err := s.db.ExecContext(ctx, "ALTER TABLE fons_command_receipts SET (autovacuum_enabled=false)"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "INSERT INTO fons_idempotency_windows VALUES ('app','command',repeat('0',32),1000,0)"); err != nil {
		t.Fatal(err)
	}
	return s
}

func estimate(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.db.QueryRowContext(t.Context(), "SELECT reltuples::bigint FROM pg_class WHERE oid='public.fons_command_receipts'::regclass").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestFirstReceiptPlans(t *testing.T) {
	ctx := t.Context()
	dsn := pgtest.Postgres(t)
	s := initialReceipts(t, dsn)
	epoch := s.own.HostEpoch
	insert := func(i int, abort error) error {
		return s.Write(ctx, epoch, func(c context.Context, tx storage.Tx) error {
			if _, err := tx.Exec(c, receiptSeries, i, i); err != nil {
				return err
			}
			tx.(*transaction).ReceiptWritten()
			return abort
		})
	}
	if err := insert(1, context.Canceled); !errors.Is(err, context.Canceled) || s.receipts.Load() != 0 {
		t.Fatal("aborted sample", err)
	}
	for i := 1; i <= seedThreshold; i++ {
		if err := insert(i, nil); err != nil {
			t.Fatal(err)
		}
	}
	if s.seeded.Load() || s.receipts.Load() != seedThreshold || estimate(t, s) > 0 {
		t.Fatal("sampled before threshold")
	}
	if err := insert(seedThreshold+1, nil); err != nil {
		t.Fatal(err)
	}
	if !s.seeded.Load() || estimate(t, s) != seedThreshold {
		t.Fatal("missing key statistics")
	}
	// Growing the table must not require another ANALYZE to keep a full-key
	// miss bounded, including on a generic prepared statement.
	if err := s.Write(ctx, epoch, func(c context.Context, tx storage.Tx) error {
		_, err := tx.Exec(c, receiptSeries, seedThreshold+2, 12016)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	checkReceiptMiss(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	again := primary(t, dsn, false)
	again.receipts.Store(seedThreshold)
	if err := again.Write(ctx, again.own.HostEpoch, func(context.Context, storage.Tx) error { return nil }); err != nil || !again.seeded.Load() || estimate(t, again) != seedThreshold {
		t.Fatal("replaced populated statistics on reopening", err)
	}
}

func checkReceiptMiss(t *testing.T, s *Store) {
	t.Helper()
	tx, err := s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`PREPARE receipt(text,text,text,text) AS SELECT issued_at,window_epoch,contract_version,request_digest,target_scope_json,outcome,result_contract,result_json,error_code,host_epoch,source_generation,committed_at,retain_until FROM fons_command_receipts WHERE app_id=$1 AND command_id=$2 AND idempotency_scope=$3 AND operation_id=$4`); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"force_generic_plan", "force_custom_plan"} {
		if _, err = tx.Exec("SET LOCAL plan_cache_mode=" + mode); err != nil {
			t.Fatal(err)
		}
		var data []byte
		if err = tx.QueryRow(`EXPLAIN (ANALYZE,BUFFERS,FORMAT JSON) EXECUTE receipt('app','command','scope',repeat('9',79))`).Scan(&data); err != nil {
			t.Fatal(err)
		}
		var rows []struct {
			Plan struct {
				Hits  int `json:"Shared Hit Blocks"`
				Reads int `json:"Shared Read Blocks"`
				Rows  int `json:"Actual Rows"`
			}
		}
		if err = json.Unmarshal(data, &rows); err != nil || len(rows) != 1 || rows[0].Plan.Rows != 0 {
			t.Fatal("bad receipt probe", err)
		}
		blocks := rows[0].Plan.Hits + rows[0].Plan.Reads
		if blocks < 1 || blocks > 128 {
			t.Fatalf("%s receipt miss visited %d blocks", mode, blocks)
		}
		t.Logf("receipt %s rows=12016 blocks=%d", mode, blocks)
	}
}

func TestOptionalReceiptStatistics(t *testing.T) {
	for _, name := range []string{"busy", "lost"} {
		t.Run(name, func(t *testing.T) {
			dsn := pgtest.Postgres(t)
			s := initialReceipts(t, dsn)
			c := observer(t, dsn)
			ctx := t.Context()
			if err := s.Write(ctx, s.own.HostEpoch, func(c context.Context, tx storage.Tx) error {
				_, err := tx.Exec(c, receiptSeries, 1, seedThreshold)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			s.receipts.Store(seedThreshold)
			if name == "busy" {
				if _, err := c.Exec(ctx, "BEGIN; LOCK TABLE fons_command_receipts IN ACCESS EXCLUSIVE MODE"); err != nil {
					t.Fatal(err)
				}
			} else {
				terminate(t, c, s.keeper.PgConn().PID())
			}
			calls := 0
			fn := func(c context.Context, tx storage.Tx) error {
				calls++
				_, err := tx.Exec(c, "UPDATE fons_idempotency_windows SET retired_before=retired_before+1")
				return err
			}
			if err := s.Write(ctx, "stale", fn); !errors.Is(err, storage.ErrOwnershipLost) || s.seeded.Load() {
				t.Fatal("stale epoch", err)
			}
			err := s.Write(ctx, s.own.HostEpoch, fn)
			if !s.seeded.Load() {
				t.Fatal("missing attempt")
			}
			if name == "lost" {
				if !errors.Is(err, storage.ErrOwnershipLost) || calls != 0 {
					t.Fatal("lost ownership", err, calls)
				}
				return
			}
			if _, e := c.Exec(ctx, "ROLLBACK"); e != nil {
				t.Fatal(e)
			}
			var n int
			if err != nil || calls != 1 || c.QueryRow(ctx, "SELECT retired_before FROM fons_idempotency_windows").Scan(&n) != nil || n != 1 {
				t.Fatal("independent write", err, calls, n)
			}
			if err := s.Write(ctx, s.own.HostEpoch, fn); err != nil || calls != 2 || estimate(t, s) > 0 {
				t.Fatal("unexpected retry", err)
			}
		})
	}
}
