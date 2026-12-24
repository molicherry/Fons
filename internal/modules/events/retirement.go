//go:build fons_data

package events

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"fons.dev/fons/internal/fault"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/storage"
)

type retirement struct {
	op, app, ns, stream string
	floor, next         int64
	consumers           []string
	done                bool
}

// Retire uses two independently recoverable transactions per consumer. A lost
// confirmation is retried under the same operation ID. No cross-store locks
// or in-memory acknowledgements are required.
func (o Outbox) Retire(ctx context.Context, stream, op string, next int64, targets map[string]Inbox) error {
	return o.RetireNamespace(ctx, o.Source.Namespace(), stream, op, next, targets)
}

// RetireNamespace can reclaim acknowledged prefixes across a restore. The
// original stream identity remains fixed throughout the confirmation cycle.
func (o Outbox) RetireNamespace(ctx context.Context, ns, stream, op string, next int64, targets map[string]Inbox) error {
	lineage, ok := strings.CutPrefix(ns, o.Source.Ownership().StorageIdentity+".")
	if !ok || len(lineage) != 32 || strings.Trim(lineage, "0123456789abcdef") != "" || !ex.Names(stream, op) || next <= 1 {
		return fault.New("INVALID_ARGUMENT", "event.retire")
	}
	r := retirement{op: op, app: o.Source.AppID(), ns: ns, stream: stream, next: next}
	if err := o.prepare(ctx, &r); err != nil || r.done {
		return err
	}
	for _, id := range r.consumers {
		target, ok := targets[id]
		if !ok || target.Consumer != id || target.Namespace != r.ns || target.Stream != r.stream || target.Target == nil || target.Target.AppID() != r.app {
			return fault.New("DEPENDENCY_BLOCKED", "event.retire-target")
		}
		if err := target.confirm(ctx, r); err != nil {
			return err
		}
		if err := o.Source.Update(ctx, func(c context.Context, tx storage.Tx) error {
			_, err := tx.Exec(c, `INSERT INTO event_retirement_acks(app_id,operation_id,consumer_id,confirmed_floor,confirmed_at) VALUES(?,?,?,?,?) ON CONFLICT DO NOTHING`, r.app, r.op, id, next, o.Clock.Millis())
			return err
		}); err != nil {
			return err
		}
	}
	return o.finishRetirement(ctx, r)
}

func (o Outbox) prepare(ctx context.Context, r *retirement) error {
	return o.Source.Update(ctx, func(c context.Context, tx storage.Tx) error {
		last, floor, err := o.lockNamespace(c, tx, r.ns, r.stream)
		if err != nil {
			return err
		}
		var stream, ns, state, required string
		var next int64
		err = tx.QueryRow(c, `SELECT source_namespace,stream_id,old_floor,new_floor,required_consumers,state FROM event_retirements WHERE app_id=? AND operation_id=?`, r.app, r.op).Scan(&ns, &stream, &r.floor, &next, &required, &state)
		if err == nil {
			if r.ns != ns || stream != r.stream || next != r.next {
				return fault.New("CONFLICT", "event.retire-operation")
			}
			r.done = state == "confirmed"
			return json.Unmarshal([]byte(required), &r.consumers)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		r.floor = floor
		if r.next <= floor || r.next-1 > last || r.next-floor > ex.Batch {
			return fault.New("CONFLICT", "event.retire-range")
		}
		var n int64
		// Do not persist a request that a stopped consumer can never confirm.
		if err = tx.QueryRow(c, `SELECT COUNT(*) FROM event_subscriptions WHERE app_id=? AND source_namespace=? AND stream_id=? AND state='draining' AND end_sequence>=? AND end_sequence<?`, r.app, r.ns, r.stream, floor, r.next-1).Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			return fault.New("CONFLICT", "event.split-at-drain")
		}
		args := []any{r.app, r.ns, r.stream, floor, r.next}
		if err = tx.QueryRow(c, `SELECT COUNT(*) FROM outbox_events WHERE app_id=? AND source_namespace=? AND stream_id=? AND stream_sequence>=? AND stream_sequence<? AND created_at<=?`, append(args, o.Clock.Millis()-ex.RetentionMS)...).Scan(&n); err != nil {
			return err
		}
		if n != r.next-floor {
			return fault.New("CONFLICT", "event.retention-window")
		}
		rows, err := tx.Query(c, `SELECT DISTINCT d.consumer_id,d.state FROM outbox_events e JOIN outbox_deliveries d ON d.app_id=e.app_id AND d.source_namespace=e.source_namespace AND d.event_id=e.event_id WHERE e.app_id=? AND e.source_namespace=? AND e.stream_id=? AND e.stream_sequence>=? AND e.stream_sequence<? ORDER BY d.consumer_id`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		r.consumers = []string{}
		for rows.Next() {
			var id, st string
			if err = rows.Scan(&id, &st); err != nil {
				return err
			}
			if st != "acknowledged" {
				return fault.New("CONFLICT", "event.unconfirmed")
			}
			r.consumers = append(r.consumers, id)
		}
		if err = rows.Err(); err != nil {
			return err
		}
		data, _ := json.Marshal(r.consumers)
		_, err = tx.Exec(c, `INSERT INTO event_retirements(app_id,operation_id,source_namespace,stream_id,old_floor,new_floor,required_consumers,state) VALUES(?,?,?,?,?,?,?,'pending')`, r.app, r.op, r.ns, r.stream, floor, r.next, string(data))
		return err
	})
}
func (i Inbox) confirm(ctx context.Context, r retirement) error {
	return i.Target.Update(ctx, func(c context.Context, tx storage.Tx) error {
		// A draining subscription may end inside the requested prefix. It can
		// confirm only a prefix it actually consumed. Split at the end boundary.
		var from, to int64
		var stream string
		e := tx.QueryRow(c, `SELECT stream_id,old_floor,new_floor FROM consumer_retirements WHERE app_id=? AND consumer_id=? AND source_namespace=? AND operation_id=?`, r.app, i.Consumer, r.ns, r.op).Scan(&stream, &from, &to)
		if e == nil {
			if from != r.floor || to != r.next || stream != r.stream {
				return fault.New("CONFLICT", "event.retire-operation")
			}
			return nil
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		if e = ex.Changed(tx.Exec(c, `UPDATE consumer_offsets SET retention_floor=?,revision=revision+1 WHERE app_id=? AND consumer_id=? AND source_namespace=? AND stream_id=? AND retention_floor=? AND last_sequence>=?`, r.next, r.app, i.Consumer, r.ns, r.stream, r.floor, r.next-1)); e != nil {
			return e
		}
		if _, e = tx.Exec(c, `INSERT INTO consumer_retirements(app_id,consumer_id,source_namespace,stream_id,operation_id,old_floor,new_floor) VALUES(?,?,?,?,?,?,?)`, r.app, i.Consumer, r.ns, r.stream, r.op, r.floor, r.next); e != nil {
			return e
		}
		_, e = tx.Exec(c, `DELETE FROM inbox_receipts WHERE app_id=? AND consumer_id=? AND source_namespace=? AND stream_id=? AND stream_sequence<?`, r.app, i.Consumer, r.ns, r.stream, r.next)
		return e
	})
}
func (o Outbox) finishRetirement(ctx context.Context, r retirement) error {
	return o.Source.Update(ctx, func(c context.Context, tx storage.Tx) error {
		_, floor, err := o.lockNamespace(c, tx, r.ns, r.stream)
		if err != nil {
			return err
		}
		if floor != r.floor {
			return fault.New("CONFLICT", "event.retire-floor")
		}
		for _, id := range r.consumers {
			var k int64
			if err = tx.QueryRow(c, `SELECT confirmed_floor FROM event_retirement_acks WHERE app_id=? AND operation_id=? AND consumer_id=?`, r.app, r.op, id).Scan(&k); err != nil || k != r.next {
				return fault.New("CONFLICT", "event.missing-confirmation")
			}
		}
		_, err = tx.Exec(c, `DELETE FROM outbox_deliveries WHERE app_id=? AND source_namespace=? AND event_id IN (SELECT event_id FROM outbox_events WHERE app_id=? AND source_namespace=? AND stream_id=? AND stream_sequence<?)`, r.app, r.ns, r.app, r.ns, r.stream, r.next)
		if err != nil {
			return err
		}
		res, err := tx.Exec(c, `DELETE FROM outbox_events WHERE app_id=? AND source_namespace=? AND stream_id=? AND stream_sequence<?`, r.app, r.ns, r.stream, r.next)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n != r.next-r.floor {
			return fault.New("CONFLICT", "event.retire-count")
		}
		if err = ex.Changed(tx.Exec(c, `UPDATE event_capacity SET events=events-? WHERE slot=1`, n)); err != nil {
			return err
		}
		if err = ex.Changed(tx.Exec(c, `UPDATE event_streams SET retention_floor=? WHERE app_id=? AND source_namespace=? AND stream_id=? AND retention_floor=?`, r.next, r.app, r.ns, r.stream, r.floor)); err != nil {
			return err
		}
		if _, err = tx.Exec(c, `UPDATE event_subscriptions SET state='retired',revision=revision+1 WHERE app_id=? AND source_namespace=? AND stream_id=? AND state='draining' AND end_sequence<?`, r.app, r.ns, r.stream, r.next); err != nil {
			return err
		}
		return ex.Changed(tx.Exec(c, `UPDATE event_retirements SET state='confirmed' WHERE app_id=? AND operation_id=? AND state='pending'`, r.app, r.op))
	})
}
