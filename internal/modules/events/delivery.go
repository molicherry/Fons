//go:build fons_data

package events

import (
	"context"
	"database/sql"
	"errors"
	"math"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/storage"
)

type Delivery struct {
	Event             Event
	Consumer, ClaimID string
	Attempt           int64
}

// Always drive the lookup from subscriptions, even on a new store without
// table statistics. SQLite respects CROSS JOIN order. Both paths use the
// stream sequence key and the complete delivery key.
const nextSequence = `CASE WHEN s.acknowledged_sequence<9223372036854775807 THEN s.acknowledged_sequence+1 END`
const due = `
 AND e.stream_sequence=` + nextSequence + `
 AND s.state IN ('active','draining')
 AND ((d.state='pending' AND d.next_attempt_at<=?)
  OR (d.state='dispatching' AND
    (d.claim_deadline<=? OR d.claim_epoch<>? OR d.claim_term<>? OR d.claim_lineage<>?)))`

const orderedDelivery = `FROM event_subscriptions s
 CROSS JOIN outbox_events e
 CROSS JOIN outbox_deliveries d
 WHERE s.app_id=? AND s.source_namespace=?
 AND e.app_id=s.app_id AND e.source_namespace=s.source_namespace AND e.stream_id=s.stream_id
 AND d.app_id=e.app_id AND d.source_namespace=e.source_namespace
 AND d.event_id=e.event_id AND d.consumer_id=s.consumer_id` + due

// Without statistics PostgreSQL can scan the full event history once per
// claim, even for equality on a unique key. Seek to the first sequence at
// or above the watermark. The outer equality in due rejects every gap.
const postgresDelivery = `FROM event_subscriptions s
 CROSS JOIN LATERAL (
    SELECT ev.* FROM outbox_events ev
    WHERE ev.app_id=s.app_id AND ev.source_namespace=s.source_namespace AND ev.stream_id=s.stream_id
    AND ev.stream_sequence>=` + nextSequence + `
    ORDER BY ev.stream_sequence LIMIT 1
 ) e
 CROSS JOIN LATERAL (
    SELECT del.* FROM outbox_deliveries del
    WHERE del.app_id=e.app_id AND del.source_namespace=e.source_namespace
    AND del.event_id=e.event_id AND del.consumer_id=s.consumer_id LIMIT 1
 ) d
 WHERE s.app_id=? AND s.source_namespace=?` + due

func eligibleDelivery(tx storage.Tx) string {
	if storage.IsPostgres(tx) {
		return postgresDelivery
	}
	return orderedDelivery
}

const deliveryColumns = `SELECT e.app_id,e.source_namespace,e.event_id,e.stream_id,e.stream_sequence,e.owner_id,e.event_contract,e.contract_version,COALESCE(e.aggregate_key,''),COALESCE(e.aggregate_revision,0),e.payload,e.payload_digest,e.created_at,d.consumer_id,d.attempt,COALESCE(d.claim_id,''),d.state
   `
const deliveryOrder = `
   ORDER BY d.next_attempt_at,e.stream_id,e.stream_sequence,d.consumer_id LIMIT 1`

// MayHaveWork only decides whether to attempt the first claim of a turn.
// The read snapshot neither reserves a delivery nor orders a later ACK.
func (o Outbox) MayHaveWork(ctx context.Context) (bool, error) {
	var ready bool
	err := o.Source.Read(ctx, func(c context.Context, tx storage.Tx) error {
		own, now := o.Source.Ownership(), o.Clock.Millis()
		return tx.QueryRow(c, `SELECT EXISTS (SELECT 1 `+eligibleDelivery(tx)+`)`,
			own.AppID, o.Source.Namespace(), now, now, own.HostEpoch, own.OwnerTerm, own.OwnerLineage).Scan(&ready)
	})
	return ready && err == nil, err
}

// An earlier unacknowledged sequence blocks only its own consumer and stream.
// The old claim remains usable as evidence until a new CAS wins.
func (o Outbox) Claim(ctx context.Context) (*Delivery, error) {
	return o.advance(ctx, nil)
}

// AcknowledgeAndClaim is used only after the target has confirmed its
// transaction. The next send still waits for a confirmed source commit.
// A lost reply exposes no claim. On restart normal lease recovery applies.
func (o Outbox) AcknowledgeAndClaim(ctx context.Context, confirmed Delivery) (*Delivery, error) {
	if err := o.validateClaim(confirmed); err != nil {
		return nil, err
	}
	return o.advance(ctx, &confirmed)
}

func (o Outbox) advance(ctx context.Context, confirmed *Delivery) (delivery *Delivery, err error) {
	var envelopeErr error
	own := o.Source.Ownership()
	now := o.Clock.Millis()
	err = o.Source.Update(ctx, func(c context.Context, tx storage.Tx) error {
		if confirmed != nil {
			if err := o.finish(c, tx, *confirmed, nil, now); err != nil {
				return err
			}
		}
		var d Delivery
		e := &d.Event
		var payload, oldID, state string
		err := tx.QueryRow(c, deliveryColumns+eligibleDelivery(tx)+deliveryOrder, own.AppID, o.Source.Namespace(), now, now, own.HostEpoch, own.OwnerTerm, own.OwnerLineage).Scan(&e.App, &e.Namespace, &e.ID, &e.Stream, &e.Sequence, &e.Owner, &e.Contract, &e.Version, &e.Resource, &e.Revision, &payload, &e.Digest, &e.Created, &d.Consumer, &d.Attempt, &oldID, &state)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		// A malformed successor must remain unclaimed without rolling
		// back the previous ACK. SQL errors still abort the whole unit.
		e.Payload, envelopeErr = ex.StoredField([]byte(payload), ex.MaxPayload)
		if envelopeErr != nil {
			return nil
		}
		if sum, e2 := e.digest(); e2 != nil || sum != e.Digest {
			envelopeErr = fault.New("CONFLICT", "event.digest")
			return nil
		}
		// After exhausting the automatic budget only an explicit Resume
		// can put this event back into pending, for one more claim.
		if d.Attempt == math.MaxInt64 || d.Attempt >= ex.Attempts && state == "dispatching" {
			_, err = tx.Exec(c, `UPDATE outbox_deliveries SET state='failed',last_error_code='claim.exhausted' WHERE app_id=? AND source_namespace=? AND event_id=? AND consumer_id=? AND state=? AND attempt=? AND COALESCE(claim_id,'')=?`, e.App, e.Namespace, e.ID, d.Consumer, state, d.Attempt, oldID)
			return err
		}
		d.ClaimID = core.Identity()
		changed, err := tx.Exec(c, `UPDATE outbox_deliveries SET state='dispatching',attempt=attempt+1,claim_id=?,claim_lineage=?,claim_term=?,claim_epoch=?,claimed_at=?,claim_deadline=?,last_error_code=NULL WHERE app_id=? AND source_namespace=? AND event_id=? AND consumer_id=? AND state=? AND attempt=? AND COALESCE(claim_id,'')=?`, d.ClaimID, own.OwnerLineage, own.OwnerTerm, own.HostEpoch, now, now+ex.LeaseMS, e.App, e.Namespace, e.ID, d.Consumer, state, d.Attempt, oldID)
		if err != nil {
			return err
		}
		n, err := changed.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		d.Attempt++
		delivery = &d
		return nil
	})
	if err != nil {
		return nil, err
	}
	return delivery, envelopeErr
}

func (o Outbox) validateClaim(d Delivery) error {
	own, e := o.Source.Ownership(), d.Event
	if e.App != own.AppID || e.Namespace != o.Source.Namespace() {
		return fault.New("INVALID_ARGUMENT", "event.source")
	}
	if digest, err := e.digest(); err != nil || digest != e.Digest {
		return fault.New("CONFLICT", "event.digest")
	}
	return nil
}

// Finish may only acknowledge a confirmed target commit. A retry preserves
// the original envelope, recipient and event ID.
func (o Outbox) Finish(ctx context.Context, d Delivery, sendErr error) error {
	if err := o.validateClaim(d); err != nil {
		return err
	}
	now := o.Clock.Millis()
	return o.Source.Update(ctx, func(c context.Context, tx storage.Tx) error {
		return o.finish(c, tx, d, sendErr, now)
	})
}

func (o Outbox) finish(c context.Context, tx storage.Tx, d Delivery, sendErr error, now int64) error {
	own, e := o.Source.Ownership(), d.Event
	state := "acknowledged"
	var ack, code any = now, nil
	next := now
	if sendErr != nil {
		ack = nil
		code = fault.Public(sendErr).Code
		state = "pending"
		next += ex.BackoffMS(d.Attempt)
		if d.Attempt >= ex.Attempts || code == "FORBIDDEN" || code == "INVALID_ARGUMENT" {
			state = "failed"
		}
	}
	const finishDelivery = `UPDATE outbox_deliveries SET state=?,acknowledged_at=?,last_error_code=?,next_attempt_at=? WHERE app_id=? AND source_namespace=? AND event_id=? AND consumer_id=? AND state='dispatching' AND attempt=? AND claim_id=? AND claim_lineage=? AND claim_term=? AND claim_epoch=? AND EXISTS (SELECT 1 FROM outbox_events WHERE app_id=? AND source_namespace=? AND event_id=? AND payload_digest=?)`
	args := []any{state, ack, code, next, e.App, e.Namespace, e.ID, d.Consumer, d.Attempt, d.ClaimID, own.OwnerLineage, own.OwnerTerm, own.HostEpoch, e.App, e.Namespace, e.ID, e.Digest}
	if sendErr == nil && storage.IsPostgres(tx) {
		// A missing claim produces no row and cannot move the watermark.
		// A stale watermark affects zero rows, rolling back the claim update.
		const confirm = `WITH done AS (` + finishDelivery + ` RETURNING app_id,source_namespace,consumer_id)
            UPDATE event_subscriptions AS s SET acknowledged_sequence=? FROM done d
            WHERE s.app_id=d.app_id AND s.source_namespace=d.source_namespace AND s.consumer_id=d.consumer_id
              AND s.stream_id=? AND s.acknowledged_sequence=?`
		return ex.Changed(tx.Exec(c, confirm, append(args, e.Sequence, e.Stream, e.Sequence-1)...))
	}
	err := ex.Changed(tx.Exec(c, finishDelivery, args...))
	if err != nil || sendErr != nil {
		return err
	}
	return ex.Changed(tx.Exec(c, `UPDATE event_subscriptions SET acknowledged_sequence=? WHERE app_id=? AND source_namespace=? AND stream_id=? AND consumer_id=? AND acknowledged_sequence=?`, e.Sequence, e.App, e.Namespace, e.Stream, d.Consumer, e.Sequence-1))
}

// Resume is an operator action after repair, never a worker fallback.
// A replay against another failed attempt cannot authorize a new claim.
func (o Outbox) Resume(ctx context.Context, consumer, eventID string, attempt int64) error {
	if !ex.Names(consumer, eventID) || attempt < 1 || attempt == math.MaxInt64 {
		return fault.New("INVALID_ARGUMENT", "event.resume")
	}
	return o.Source.Update(ctx, func(c context.Context, tx storage.Tx) error {
		return ex.Changed(tx.Exec(c, `UPDATE outbox_deliveries SET state='pending',next_attempt_at=? WHERE app_id=? AND source_namespace=? AND consumer_id=? AND event_id=? AND attempt=? AND state='failed'`, o.Clock.Millis(), o.Source.AppID(), o.Source.Namespace(), consumer, eventID, attempt))
	})
}

type Effect func(context.Context, storage.Tx, Event) error

type Inbox struct {
	Target                                                *core.Domain
	Clock                                                 ex.Clock
	Consumer, Namespace, Stream, Owner, Contract, Version string
	Effect                                                Effect
}

// An existing offset needs only one round trip to acquire the row lock
// and read the watermarks. On first delivery a concurrent creator may win
// the insert. Only its transaction charges capacity.
func (i Inbox) lockOffset(c context.Context, tx storage.Tx, e Event) (last, floor int64, err error) {
	args := []any{e.App, i.Consumer, e.Namespace, e.Stream}
	const key = " WHERE app_id=? AND consumer_id=? AND source_namespace=? AND stream_id=?"
	// SQLite has already reserved its sole writer using BEGIN IMMEDIATE.
	// PostgreSQL needs the row lock, including for duplicate deliveries.
	statement := "SELECT last_sequence,retention_floor FROM consumer_offsets" + key
	if storage.IsPostgres(tx) {
		statement += " FOR NO KEY UPDATE"
	}
	lock := func() error { return tx.QueryRow(c, statement, args...).Scan(&last, &floor) }
	if err = lock(); !errors.Is(err, sql.ErrNoRows) {
		return
	}
	res, err := tx.Exec(c, `INSERT INTO consumer_offsets(app_id,consumer_id,source_namespace,stream_id,ordered,revision) VALUES(?,?,?,?,TRUE,1) ON CONFLICT DO NOTHING`, args...)
	if err != nil {
		return
	}
	n, err := res.RowsAffected()
	if err != nil {
		return
	}
	if n == 1 {
		if err = ex.Changed(tx.Exec(c, `UPDATE consumer_capacity SET streams=streams+1 WHERE slot=1 AND streams<256`)); err != nil {
			return 0, 0, capacity(err)
		}
	}
	err = lock()
	return
}

const receiptInsert = `INSERT INTO inbox_receipts(app_id,consumer_id,source_namespace,stream_id,event_id,stream_sequence,event_contract,payload_digest,received_at)`

// Consume requires the exact registered envelope. The effect sees only the
// short target transaction. Returning any error rolls back the inbox as well.
func (i Inbox) Consume(ctx context.Context, d Delivery) error {
	e := d.Event
	if i.Effect == nil || !ex.Names(i.Consumer) || d.Consumer != i.Consumer || e.App != i.Target.AppID() || e.Namespace != i.Namespace || e.Stream != i.Stream || e.Owner != i.Owner || e.Contract != i.Contract || e.Version != i.Version {
		return fault.New("FORBIDDEN", "event.subscription")
	}
	if sum, err := e.digest(); err != nil || sum != e.Digest {
		return fault.New("CONFLICT", "event.digest")
	}
	return i.Target.Update(ctx, func(c context.Context, tx storage.Tx) error {
		if storage.IsPostgres(tx) {
			// Lock only a contiguous predecessor. PostgreSQL rechecks the
			// predicate if another receiver advances while we wait. Only
			// the winner of both receipt keys may run the effect.
			res, err := tx.Exec(c, receiptInsert+`
				SELECT app_id,consumer_id,source_namespace,stream_id,?,?,?,?,?
				FROM consumer_offsets
				WHERE app_id=? AND consumer_id=? AND source_namespace=? AND stream_id=?
				  AND last_sequence=? AND retention_floor<=?
				FOR NO KEY UPDATE ON CONFLICT DO NOTHING`,
				e.ID, e.Sequence, e.Contract, e.Digest, i.Clock.Millis(),
				e.App, i.Consumer, e.Namespace, e.Stream, e.Sequence-1, e.Sequence)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n == 1 {
				return i.apply(c, tx, e)
			}
			// First contact, retention, gaps and conflicts still require
			// the complete locked checks, including replay identity.
		}
		last, floor, err := i.lockOffset(c, tx, e)
		if err != nil {
			return err
		}
		if e.Sequence < floor {
			return fault.New("CONFLICT", "event.retention-expired")
		}
		if e.Sequence <= last {
			var digest, stream string
			var sequence int64
			err = tx.QueryRow(c, `SELECT payload_digest,stream_id,stream_sequence FROM inbox_receipts WHERE app_id=? AND consumer_id=? AND source_namespace=? AND event_id=?`, e.App, i.Consumer, e.Namespace, e.ID).Scan(&digest, &stream, &sequence)
			if errors.Is(err, sql.ErrNoRows) {
				return fault.New("CONFLICT", "event.sequence-gap")
			}
			if err != nil {
				return err
			}
			if stream != e.Stream || sequence != e.Sequence || digest != e.Digest {
				return fault.New("CONFLICT", "event.identity")
			}
			return nil
		}
		if e.Sequence-1 != last {
			return fault.New("CONFLICT", "event.sequence-gap")
		}
		// A new contiguous event cannot have an existing receipt. Let both
		// unique constraints arbitrate before the owner effect. A conflict
		// also catches a reused event ID in another stream.
		res, err := tx.Exec(c, receiptInsert+` VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`, e.App, i.Consumer, e.Namespace, e.Stream, e.ID, e.Sequence, e.Contract, e.Digest, i.Clock.Millis())
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return fault.New("CONFLICT", "event.identity")
		}
		return i.apply(c, tx, e)
	})
}

func (i Inbox) apply(c context.Context, tx storage.Tx, e Event) error {
	if err := i.Effect(c, tx, e); err != nil {
		return err
	}
	return ex.Changed(tx.Exec(c, `UPDATE consumer_offsets SET last_sequence=?,revision=revision+1 WHERE app_id=? AND consumer_id=? AND source_namespace=? AND stream_id=? AND last_sequence=?`, e.Sequence, e.App, i.Consumer, e.Namespace, e.Stream, e.Sequence-1))
}
