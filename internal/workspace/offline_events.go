//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"strings"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/modules/events"
	rec "fons.dev/fons/internal/recovery"
)

// The primary and each outbox are independent transaction domains. Compare a
// digest over every retained delivery in order. Counts alone miss substitutions
// of event IDs or an ACK with the wrong receipt.
func deliveryDigest(ctx context.Context, db *sql.Conn, app string, s streamState, inbox bool) (string, error) {
	query := `SELECT e.stream_sequence,e.event_id,e.payload_digest,e.aggregate_key,e.aggregate_revision,e.payload,e.created_at
        FROM outbox_events e JOIN outbox_deliveries d ON d.app_id=e.app_id AND d.source_namespace=e.source_namespace AND d.event_id=e.event_id
        WHERE e.app_id=$1 AND e.source_namespace=$2 AND e.stream_id=$3 AND d.consumer_id=$4 AND e.event_contract=$5
        AND e.contract_version=$6 AND e.owner_id=$7 AND d.state='acknowledged' ORDER BY e.stream_sequence`
	args := []any{app, s.Namespace, recordStream, recordConsumer, savedContract}
	if inbox {
		query = `SELECT stream_sequence,event_id,payload_digest FROM inbox_receipts WHERE app_id=$1 AND source_namespace=$2 AND stream_id=$3 AND consumer_id=$4 AND event_contract=$5 ORDER BY stream_sequence`
	} else {
		args = append(args, headless.ContractVersion, headless.ModuleID)
	}
	rows, e := db.QueryContext(ctx, query, args...)
	if e != nil {
		return "", e
	}
	defer rows.Close()
	hash := sha256.New()
	last := s.Floor - 1
	for rows.Next() {
		ev := events.Event{App: app, Namespace: s.Namespace, Message: events.Message{Stream: recordStream, Owner: headless.ModuleID, Contract: savedContract, Version: headless.ContractVersion}}
		var payload []byte
		dst := []any{&ev.Sequence, &ev.ID, &ev.Digest}
		if !inbox {
			dst = append(dst, &ev.Resource, &ev.Revision, &payload, &ev.Created)
		}
		if e = rows.Scan(dst...); e != nil {
			return "", e
		}
		ev.Payload = payload
		if ev.Sequence != last+1 || !storageID.MatchString(ev.ID) || len(ev.Digest) != 64 || !inbox && !ev.ValidStored() {
			return "", rec.Invalid("delivery")
		}
		fmt.Fprintf(hash, "%d %s %s\n", ev.Sequence, ev.ID, ev.Digest)
		last = ev.Sequence
	}
	if e = rows.Err(); e != nil {
		return "", e
	}
	if last != s.Last {
		return "", rec.Invalid("sequence")
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

func outboxInventory(ctx context.Context, db *sql.Conn, d databaseState, app string, fresh bool) ([]streamState, error) {
	rows, e := db.QueryContext(ctx, `SELECT s.source_namespace,s.last_sequence,s.retention_floor,u.acknowledged_sequence
    FROM event_streams s JOIN event_subscriptions u ON s.app_id=u.app_id AND s.source_namespace=u.source_namespace AND s.stream_id=u.stream_id
    WHERE s.app_id=$1 AND s.stream_id=$2 AND u.consumer_id=$3 AND u.state='active' ORDER BY s.source_namespace LIMIT 257`, app, recordStream, recordConsumer)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []streamState{}
	var remaining, ever int64
	current := false
	for rows.Next() {
		var s streamState
		var ack int64
		if e = rows.Scan(&s.Namespace, &s.Last, &s.Floor, &ack); e != nil {
			return nil, e
		}
		lineage, ok := strings.CutPrefix(s.Namespace, d.Ref.Storage+".")
		if !ok || !storageID.MatchString(lineage) || len(out) >= 255 || ack != s.Last || s.Floor < 1 || s.Floor-1 > s.Last {
			return nil, rec.Invalid("outbox-not-drained")
		}
		current = current || lineage == d.Owner.Lineage
		remaining += s.Last - (s.Floor - 1)
		ever += s.Last
		out = append(out, s)
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	// A freshly restored term 1 has no active stream yet. Startup creates
	// it under the next epoch, while old streams keep their original digests.
	if (!current && !fresh) || ever != d.Revisions {
		return nil, rec.Invalid("stream-count")
	}
	if e = checkTrue(ctx, db, "event-capacity", `SELECT streams=$1 AND events=$2 AND streams=(SELECT COUNT(*) FROM event_streams)
     AND streams=(SELECT COUNT(*) FROM event_subscriptions) AND events=(SELECT COUNT(*) FROM outbox_events)
     AND events=(SELECT COUNT(*) FROM outbox_deliveries) AND NOT EXISTS(SELECT 1 FROM event_retirements WHERE state<>'confirmed')
     FROM event_capacity WHERE slot=1`, len(out), remaining); e != nil {
		return nil, e
	}
	for i, s := range out {
		if out[i].Digest, e = deliveryDigest(ctx, db, app, s, false); e != nil {
			return nil, e
		}
	}
	return out, nil
}

func (x *applicationState) checkInbox(ctx context.Context, db *sql.Conn) error {
	n := 0
	var remaining int64
	for _, d := range x.Databases {
		for _, s := range d.Streams {
			if s.Last == 0 {
				continue
			}
			n++
			if err := checkTrue(ctx, db, "consumer-watermark", `SELECT o.last_sequence=$1 AND o.retention_floor=$2 AND b.saved=$1 AND o.ordered=TRUE
               FROM consumer_offsets o JOIN example_event_counts b ON b.app_id=o.app_id AND b.source_namespace=o.source_namespace
               WHERE o.app_id=$3 AND o.source_namespace=$4 AND o.stream_id=$5 AND o.consumer_id=$6`, s.Last, s.Floor, x.Config.App, s.Namespace, recordStream, recordConsumer); err != nil {
				return err
			}
			sum, err := deliveryDigest(ctx, db, x.Config.App, s, true)
			if err != nil {
				return err
			}
			if sum != s.Digest {
				return rec.Invalid("inbox")
			}
			x.EventEffects += s.Last
			remaining += s.Last - (s.Floor - 1)
		}
	}
	if n+len(x.Databases) > 256 {
		return rec.Invalid("consumer-capacity")
	}
	return checkTrue(ctx, db, "inbox-count", `SELECT streams=$1 AND streams=(SELECT COUNT(*) FROM consumer_offsets)
      AND streams=(SELECT COUNT(*) FROM example_event_counts) AND $2=(SELECT COUNT(*) FROM inbox_receipts)
      FROM consumer_capacity WHERE slot=1`, n, remaining)
}
