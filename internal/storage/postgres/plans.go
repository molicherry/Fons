//go:build fons_data

package postgres

import (
	"context"
	"time"
)

const seedThreshold = 128

// Before the first automatic maintenance pass, growing tables can retain
// an estimate of zero rows. An equality miss then scans every receipt or
// delivery in the same application. Sample just the index keys once. An
// ordinary write always runs in its own newly fenced transaction, even if
// this optional catalog update fails or times out.
func (s *Store) seedPlans(parent context.Context, epoch string) {
	ctx, cancel := context.WithTimeout(parent, 200*time.Millisecond)
	defer cancel()
	_ = s.run(ctx, epoch, false, false, func(ctx context.Context, t *transaction) error {
		if _, err := t.raw.ExecContext(ctx, "SET LOCAL lock_timeout='20ms'"); err != nil {
			return err
		}
		// Do not take table locks while iterating a result set. Never interpolate
		// catalog data into statements, even in a database owned by this role.
		rows, err := t.raw.QueryContext(ctx, `SELECT relname FROM pg_catalog.pg_class
   WHERE relnamespace='public'::regnamespace AND relkind='r'
   AND relname IN ('fons_command_receipts','outbox_events','outbox_deliveries')
   AND reltuples<=0 AND pg_has_role(relowner,'USAGE')
   AND pg_relation_size(oid) BETWEEN 1 AND 16777216 ORDER BY relname`)
		if err != nil {
			return err
		}
		defer rows.Close()
		var statements []string
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return err
			}
			switch name {
			case "fons_command_receipts":
				statements = append(statements, "ANALYZE (SKIP_LOCKED) public.fons_command_receipts(app_id,command_id,idempotency_scope,operation_id)")
			case "outbox_events":
				statements = append(statements, "ANALYZE (SKIP_LOCKED) public.outbox_events(app_id,source_namespace,event_id,stream_id,stream_sequence)")
			case "outbox_deliveries":
				statements = append(statements, "ANALYZE (SKIP_LOCKED) public.outbox_deliveries(app_id,source_namespace,event_id,consumer_id,state)")
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for _, stmt := range statements {
			if _, err := t.raw.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		return nil
	})
}
