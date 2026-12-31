//go:build fons_data

package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/modules/events"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/postgres"
)

const (
	recordStream   = "records"
	recordConsumer = "example.metrics"
	savedContract  = "example.record.saved"
)

func eventEffects() storage.Migration {
	return storage.Migration{Owner: recordConsumer, ID: "0001", SQL: `CREATE TABLE example_event_counts(
  app_id TEXT NOT NULL REFERENCES fons_meta(app_id),source_namespace TEXT NOT NULL,
  saved BIGINT NOT NULL CHECK(saved>0), PRIMARY KEY(app_id,source_namespace)
 );`}
}
func (h *Host) attachStream(ctx context.Context, d *core.Domain) error {
	if !h.config.Events {
		return nil
	}
	return (events.Outbox{Source: d}).Subscribe(ctx, recordStream, recordConsumer)
}

// There is one active records binding under shared admission. Only its
// PostgreSQL command writes contend for the same ordered stream. Attached
// sources are PostgreSQL, even when the primary uses SQLite.
func (h *Host) recordWriter(d *core.Domain, target func() string) *core.Domain {
	if h.data.publishers != nil && h.recordsOnPostgres(d) {
		return d.WithWriteGroups(h.data.groups, target)
	}
	return d
}

func (h *Host) recordContext(c context.Context, d *core.Domain, operation string) context.Context {
	if h.recordsOnPostgres(d) {
		return postgres.ProbeOperation(c, d.Ownership(), control.ReceiptKey{CommandID: headless.CommandID, IdempotencyScope: scope, OperationID: operation})
	}
	return c
}

func recordKey(id string) string {
	key := sha256.Sum256([]byte(id))
	return hex.EncodeToString(key[:])
}

func (h *Host) recordControl(d *core.Domain, repo businessControl) control.Repository {
	if h.recordsOnPostgres(d) {
		repo.Repository = &windowProbe{Repository: repo.Repository, app: d.AppID(), identity: repo.identity}
	}
	if !h.config.Events {
		return repo
	}
	return publishingControl{repo, events.Outbox{Source: d}}
}

type publishingControl struct {
	businessControl
	out events.Outbox
}

// The built-in record command produces one saved revision per success.
// Insert the immutable receipt before locking the stream. Both operations
// borrow the original transaction, so any publication error rolls back
// the receipt and the record too. A replay never inserts a new receipt.
func (p publishingControl) PutReceipt(ctx context.Context, tx storage.Tx, r control.Receipt) error {
	if err := p.businessControl.PutReceipt(ctx, tx, r); err != nil || r.Outcome != "succeeded" {
		return err
	}
	var target struct {
		ID string `json:"record_id"`
	}
	var saved projection
	if r.Key.CommandID != headless.CommandID || r.ContractVersion != headless.ContractVersion ||
		r.ResultContract != headless.CommandID+"@"+headless.ContractVersion ||
		decode(r.Target, &target) != nil || decode(r.Result, &saved) != nil ||
		saved.ID == "" || saved.ID != target.ID || saved.Revision < 1 {
		return invalid("event.record-receipt")
	}
	key := recordKey(saved.ID)
	payload, _ := json.Marshal(map[string]string{"resource": key})
	_, err := p.out.Publish(ctx, tx, events.Message{
		Stream: recordStream, Owner: headless.ModuleID, Contract: savedContract, Version: headless.ContractVersion,
		Resource: key, Revision: saved.Revision, Payload: payload})
	return err
}

func (h *Host) inbox(d *core.Domain) events.Inbox {
	return events.Inbox{Target: h.primary, Consumer: recordConsumer, Namespace: d.Namespace(), Stream: recordStream,
		Owner: headless.ModuleID, Contract: savedContract, Version: headless.ContractVersion, Effect: func(c context.Context, tx storage.Tx, e events.Event) error {
			_, err := tx.Exec(c, `INSERT INTO example_event_counts(app_id,source_namespace,saved) VALUES(?,?,1) ON CONFLICT(app_id,source_namespace) DO UPDATE SET saved=example_event_counts.saved+1`, e.App, e.Namespace)
			return err
		}}
}
