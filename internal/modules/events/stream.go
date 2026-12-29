//go:build fons_data

// Package events implements source-local outbox and target-local ordered inbox.
// Only trusted transaction owners can publish or run a consumer effect.
package events

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"math"
	"strings"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/storage"
)

//go:embed outbox.sqlite.sql
var outSQLite string

//go:embed outbox.postgres.sql
var outPG string

//go:embed inbox.sqlite.sql
var inSQLite string

//go:embed inbox.postgres.sql
var inPG string

func OutboxMigration(pg bool) storage.Migration {
	ddl := outSQLite
	if pg {
		ddl = outPG
	}
	return storage.Migration{Owner: "fons.outbox", ID: "0001", SQL: ddl + `
ALTER TABLE event_subscriptions ADD COLUMN acknowledged_sequence BIGINT NOT NULL DEFAULT 0 CHECK (acknowledged_sequence>=0);
CREATE TABLE event_capacity(slot INTEGER PRIMARY KEY CHECK(slot=1),streams INTEGER NOT NULL CHECK(streams BETWEEN 0 AND 256),events INTEGER NOT NULL CHECK(events BETWEEN 0 AND 32768));
INSERT INTO event_capacity VALUES(1,0,0);
CREATE UNIQUE INDEX event_one_retirement ON event_retirements(app_id,source_namespace,stream_id) WHERE state='pending';
CREATE INDEX outbox_history ON outbox_events(app_id,source_namespace,stream_id,stream_sequence,created_at);`}
}
func InboxMigration(pg bool) storage.Migration {
	ddl := inSQLite
	if pg {
		ddl = inPG
	}
	return storage.Migration{Owner: "fons.inbox", ID: "0001", SQL: ddl + `
CREATE TABLE consumer_capacity(slot INTEGER PRIMARY KEY CHECK(slot=1),streams INTEGER NOT NULL CHECK(streams BETWEEN 0 AND 256));
INSERT INTO consumer_capacity VALUES(1,0);
CREATE TABLE consumer_retirements(
 app_id TEXT NOT NULL,consumer_id TEXT NOT NULL,source_namespace TEXT NOT NULL,stream_id TEXT NOT NULL,
 operation_id TEXT NOT NULL,old_floor BIGINT NOT NULL,new_floor BIGINT NOT NULL,
 PRIMARY KEY(app_id,consumer_id,source_namespace,operation_id)
);`}
}

type Outbox struct {
	Source *core.Domain
	Clock  ex.Clock
}
type Message struct {
	Stream   string          `json:"stream_id"`
	Owner    string          `json:"owner_id"`
	Contract string          `json:"event_contract"`
	Version  string          `json:"contract_version"`
	Resource string          `json:"aggregate_key,omitempty"`
	Revision int64           `json:"aggregate_revision,string,omitempty"`
	Payload  json.RawMessage `json:"payload"`
}
type Event struct {
	Message
	App       string `json:"app_id"`
	Namespace string `json:"source_namespace"`
	ID        string `json:"event_id"`
	Sequence  int64  `json:"stream_sequence,string"`
	Created   int64  `json:"created_at,string"`
	Digest    string `json:"payload_digest,omitempty"`
}

func (e Event) digest() (string, error) {
	if !ex.Names(e.Stream, e.Owner, e.Contract, e.Version, e.Namespace, e.ID) || e.App == "" || e.Sequence < 1 || e.Created < 0 || len(e.Payload) > ex.MaxPayload || !strings.HasPrefix(strings.TrimSpace(string(e.Payload)), "{") ||
		(e.Resource == "" && e.Revision != 0) || (e.Resource != "" && (!ex.Names(e.Resource) || e.Revision <= 0)) {
		return "", fault.New("INVALID_ARGUMENT", "event.envelope")
	}
	e.Digest = ""
	d, err := jsonwire.Digest(e)
	if err != nil {
		return "", fault.New("INVALID_ARGUMENT", "event.payload")
	}
	return d, nil
}

// Take the same stream lock for fanout, subscription changes and retirement.
func (o Outbox) lock(c context.Context, tx storage.Tx, stream string) (int64, int64, error) {
	return o.lockNamespace(c, tx, o.Source.Namespace(), stream)
}

func (o Outbox) lockNamespace(c context.Context, tx storage.Tx, ns, stream string) (int64, int64, error) {
	app := o.Source.AppID()
	r, err := tx.Exec(c, `UPDATE event_streams SET last_sequence=last_sequence WHERE app_id=? AND source_namespace=? AND stream_id=?`, app, ns, stream)
	if err = ex.Changed(r, err); err != nil {
		return 0, 0, err
	}
	var last, floor int64
	err = tx.QueryRow(c, `SELECT last_sequence,retention_floor FROM event_streams WHERE app_id=? AND source_namespace=? AND stream_id=?`, app, ns, stream).Scan(&last, &floor)
	return last, floor, err
}

// Subscribe selects complete replay. A fresh consumer cannot jump over a
// retired prefix. Reopening an existing active subscription is idempotent.
func (o Outbox) Subscribe(ctx context.Context, stream, consumer string) error {
	if !ex.Names(stream, consumer) {
		return fault.New("INVALID_ARGUMENT", "event.subscription")
	}
	app, ns := o.Source.AppID(), o.Source.Namespace()
	return o.Source.Update(ctx, func(c context.Context, tx storage.Tx) error {
		rs, err := tx.Exec(c, `INSERT INTO event_streams(app_id,source_namespace,stream_id) VALUES(?,?,?) ON CONFLICT DO NOTHING`, app, ns, stream)
		if err != nil {
			return err
		}
		if n, _ := rs.RowsAffected(); n == 1 {
			if e := ex.Changed(tx.Exec(c, `UPDATE event_capacity SET streams=streams+1 WHERE slot=1 AND streams<256`)); e != nil {
				return capacity(e)
			}
		}
		_, floor, err := o.lock(c, tx, stream)
		if err != nil {
			return err
		}
		var state string
		err = tx.QueryRow(c, `SELECT state FROM event_subscriptions WHERE app_id=? AND source_namespace=? AND stream_id=? AND consumer_id=?`, app, ns, stream, consumer).Scan(&state)
		if err == nil && state == "active" {
			return nil
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if state != "" || floor != 1 {
			return fault.New("CONFLICT", "event.replay-unavailable")
		}
		var n int
		if err = tx.QueryRow(c, `SELECT COUNT(*) FROM event_retirements WHERE app_id=? AND source_namespace=? AND stream_id=? AND state='pending'`, app, ns, stream).Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			return fault.New("CONFLICT", "event.retiring")
		}
		if err = tx.QueryRow(c, `SELECT COUNT(*) FROM event_subscriptions WHERE app_id=? AND source_namespace=? AND stream_id=?`, app, ns, stream).Scan(&n); err != nil {
			return err
		}
		if n >= 16 {
			return fault.New("RESOURCE_EXHAUSTED", "event.consumers")
		}
		if _, err = tx.Exec(c, `INSERT INTO event_subscriptions(app_id,source_namespace,stream_id,consumer_id,start_sequence,state,revision) VALUES(?,?,?,?,1,'active',1)`, app, ns, stream, consumer); err != nil {
			return err
		}
		_, err = tx.Exec(c, `INSERT INTO outbox_deliveries(app_id,source_namespace,event_id,consumer_id,state,next_attempt_at) SELECT app_id,source_namespace,event_id,?,'pending',? FROM outbox_events WHERE app_id=? AND source_namespace=? AND stream_id=?`, consumer, o.Clock.Millis(), app, ns, stream)
		return err
	})
}
func (o Outbox) Drain(ctx context.Context, stream, consumer string, revision int64) error {
	app, ns := o.Source.AppID(), o.Source.Namespace()
	return o.Source.Update(ctx, func(c context.Context, tx storage.Tx) error {
		last, _, err := o.lock(c, tx, stream)
		if err != nil {
			return err
		}
		if revision <= 0 || revision >= math.MaxInt64 {
			return fault.New("INVALID_ARGUMENT", "event.revision")
		}
		return ex.Changed(tx.Exec(c, `UPDATE event_subscriptions SET state='draining',end_sequence=?,revision=revision+1 WHERE app_id=? AND source_namespace=? AND stream_id=? AND consumer_id=? AND revision=? AND state='active'`, last, app, ns, stream, consumer, revision))
	})
}

func capacity(err error) error {
	if fault.Public(err).Code == "CONFLICT" {
		return fault.New("RESOURCE_EXHAUSTED", "event.capacity")
	}
	return err
}

// An atomic increment holds the same stream lock as subscription changes
// and retirement. All later failures, including capacity rejection, must
// roll the allocation back with the owner's business transaction.
func (o Outbox) allocate(c context.Context, tx storage.Tx, stream string) (int64, error) {
	app, ns := o.Source.AppID(), o.Source.Namespace()
	var seq int64
	err := tx.QueryRow(c, `UPDATE event_streams SET last_sequence=last_sequence+1
    WHERE app_id=? AND source_namespace=? AND stream_id=? AND last_sequence<9223372036854775807
    RETURNING last_sequence`, app, ns, stream).Scan(&seq)
	if !errors.Is(err, sql.ErrNoRows) {
		return seq, err
	}
	// Distinguish an exhausted sequence from a missing stream without
	// adding a separate round trip to a successful publication.
	err = tx.QueryRow(c, `SELECT last_sequence FROM event_streams WHERE app_id=? AND source_namespace=? AND stream_id=?`, app, ns, stream).Scan(&seq)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if seq == math.MaxInt64 {
		return 0, fault.New("RESOURCE_EXHAUSTED", "event.sequence")
	}
	return 0, fault.New("CONFLICT", "execution.cas")
}

// Keep the stream lock in a separate statement. In READ COMMITTED, a
// publisher that waited for a subscription change needs the next statement's
// snapshot for fanout. An empty fanout is a successful publication.
const publishBatch = `WITH charged AS (
 UPDATE event_capacity SET events=events+1 WHERE slot=1 AND events<32768 RETURNING slot
), published AS (
 INSERT INTO outbox_events(app_id,source_namespace,event_id,stream_id,stream_sequence,event_contract,contract_version,owner_id,aggregate_key,aggregate_revision,payload,payload_digest,created_at)
 SELECT ?,?,?,?,?,?,?,?,?,?,?,?,? FROM charged
 RETURNING app_id,source_namespace,event_id,stream_id,created_at
), deliveries AS (
 INSERT INTO outbox_deliveries(app_id,source_namespace,event_id,consumer_id,state,next_attempt_at)
 SELECT e.app_id,e.source_namespace,e.event_id,s.consumer_id,'pending',e.created_at
 FROM published e JOIN event_subscriptions s USING(app_id,source_namespace,stream_id)
 WHERE s.state='active'
)
SELECT EXISTS (SELECT 1 FROM published)`

// Publish borrows the business transaction. The caller must propagate errors
// so the original effect and the gap-free allocation roll back together.
func (o Outbox) Publish(c context.Context, tx storage.Tx, v Message) (Event, error) {
	var e Event
	if tx.SourceIdentity() != o.Source.Ownership().StorageIdentity {
		return e, fault.New("INVALID_ARGUMENT", "transaction.source-mismatch")
	}
	sequence, err := o.allocate(c, tx, v.Stream)
	if err != nil {
		return e, err
	}
	e = Event{Message: v, App: o.Source.AppID(), Namespace: o.Source.Namespace(), Sequence: sequence, Created: o.Clock.Millis(), ID: core.Identity()}
	e.Digest, err = e.digest()
	if err != nil {
		return Event{}, err
	}
	var key, revision any
	if v.Resource != "" {
		key = v.Resource
		revision = v.Revision
	}
	args := []any{e.App, e.Namespace, e.ID, e.Stream, e.Sequence, v.Contract, v.Version, v.Owner, key, revision, string(v.Payload), e.Digest, e.Created}
	if storage.IsPostgres(tx) {
		var published bool
		if err = tx.QueryRow(c, publishBatch, args...).Scan(&published); err != nil {
			return Event{}, err
		}
		if !published {
			return Event{}, fault.New("RESOURCE_EXHAUSTED", "event.capacity")
		}
		return e, nil
	}
	if err = ex.Changed(tx.Exec(c, `UPDATE event_capacity SET events=events+1 WHERE slot=1 AND events<32768`)); err != nil {
		return Event{}, capacity(err)
	}
	_, err = tx.Exec(c, `INSERT INTO outbox_events(app_id,source_namespace,event_id,stream_id,stream_sequence,event_contract,contract_version,owner_id,aggregate_key,aggregate_revision,payload,payload_digest,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, args...)
	if err != nil {
		return Event{}, err
	}
	_, err = tx.Exec(c, `INSERT INTO outbox_deliveries(app_id,source_namespace,event_id,consumer_id,state,next_attempt_at) SELECT app_id,source_namespace,?,consumer_id,'pending',? FROM event_subscriptions WHERE app_id=? AND source_namespace=? AND stream_id=? AND state='active'`, e.ID, e.Created, e.App, e.Namespace, e.Stream)
	return e, err
}
