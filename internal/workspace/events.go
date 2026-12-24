//go:build fons_data

package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/modules/events"
	"fons.dev/fons/internal/storage"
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
func (h *Host) recordWriter(d *core.Domain) *core.Domain {
	if h.data.publishers != nil && (h.config.Driver == "postgres" || d.Ownership().StorageIdentity != h.config.StorageID) {
		return d.WithWriteLimit(h.data.publishers)
	}
	return d
}

type emittingWriter struct {
	writer headless.RecordWriter
	tx     storage.Tx
	out    events.Outbox
}

func recordKey(id string) string {
	key := sha256.Sum256([]byte(id))
	return hex.EncodeToString(key[:])
}
func (w emittingWriter) Put(c context.Context, v headless.RecordMutation, id string) (json.RawMessage, error) {
	result, e := w.writer.Put(c, v, id)
	if e != nil {
		return nil, e
	}
	// Only a revision and opaque resource key leave this store.
	payload, _ := json.Marshal(map[string]string{"resource": recordKey(v.RecordID)})
	_, e = w.out.Publish(c, w.tx, events.Message{
		Stream: recordStream, Owner: headless.ModuleID, Contract: savedContract, Version: headless.ContractVersion,
		Resource: recordKey(v.RecordID), Revision: v.ExpectedRevision + 1, Payload: payload})
	if e != nil {
		return nil, e
	}
	return result, nil
}
func (h *Host) repositories(d *core.Domain) []core.RepositoryBinding {
	list := headless.Repositories()
	if h.config.Events {
		for j, b := range list {
			if b.ID != headless.RepositoryID {
				continue
			}
			list[j].Bind = func(c context.Context, tx storage.Tx, app string, target json.RawMessage) (any, error) {
				writer, e := b.Bind(c, tx, app, target)
				if e != nil {
					return nil, e
				}
				return emittingWriter{writer.(headless.RecordWriter), tx, events.Outbox{Source: d}}, nil
			}
		}
	}
	return list
}
func (h *Host) inbox(d *core.Domain) events.Inbox {
	return events.Inbox{Target: h.primary, Consumer: recordConsumer, Namespace: d.Namespace(), Stream: recordStream,
		Owner: headless.ModuleID, Contract: savedContract, Version: headless.ContractVersion, Effect: func(c context.Context, tx storage.Tx, e events.Event) error {
			_, err := tx.Exec(c, `INSERT INTO example_event_counts(app_id,source_namespace,saved) VALUES(?,?,1) ON CONFLICT(app_id,source_namespace) DO UPDATE SET saved=example_event_counts.saved+1`, e.App, e.Namespace)
			return err
		}}
}
