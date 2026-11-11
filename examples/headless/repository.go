package headless

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"unicode/utf8"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/storage"
)

const RepositoryID = "example.transform.records"

// RecordWriter is the only write capability lent to the business command.
// The private implementation is bound to one app and authorized record target.
type RecordWriter interface {
	Put(context.Context, RecordMutation, string) (json.RawMessage, error)
}

type RecordMutation struct {
	RecordID, Text   string
	ExpectedRevision int64
}

// RecordSnapshot includes existence and revision so even an absent row is a
// constraining read. The Host retains this evidence outside the business plan.
type RecordSnapshot struct {
	RecordID string `json:"record_id"`
	Text     string `json:"text"`
	Revision int64  `json:"revision,string"`
	Exists   bool   `json:"exists"`
}

func queryRecord(ctx context.Context, reads core.ReadServices, recordID string) (RecordSnapshot, error) {
	raw, _ := json.Marshal(target{RecordID: recordID})
	result, err := reads.Query(ctx, QueryID, raw)
	if err != nil {
		return RecordSnapshot{}, err
	}
	var snapshot RecordSnapshot
	if err = jsonwire.StrictDecode(result, &snapshot); err != nil {
		return RecordSnapshot{}, err
	}
	return snapshot, nil
}

// Queries and Repositories are called only by the trusted composition root.
// Business callbacks receive the bound interfaces rather than these factories.
func Queries() []core.QueryBinding {
	return []core.QueryBinding{{ID: QueryID, Owner: ModuleID,
		Validate: func(raw json.RawMessage) (json.RawMessage, json.RawMessage, error) {
			target, err := NewCommand().ValidateTarget(raw)
			return target, target, err
		},
		Read: func(ctx context.Context, tx storage.Tx, appID string, raw json.RawMessage) (json.RawMessage, error) {
			var target target
			if err := jsonwire.StrictDecode(raw, &target); err != nil {
				return nil, err
			}
			snapshot := RecordSnapshot{RecordID: target.RecordID}
			err := tx.QueryRow(ctx, `SELECT text,revision FROM example_transform_records WHERE app_id=? AND record_id=?`, appID, target.RecordID).Scan(&snapshot.Text, &snapshot.Revision)
			if err == nil {
				snapshot.Exists = true
			} else if !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
			return json.Marshal(snapshot)
		},
	}}
}

func Repositories() []core.RepositoryBinding {
	return []core.RepositoryBinding{{ID: RepositoryID, Owner: ModuleID,
		Bind: func(ctx context.Context, tx storage.Tx, appID string, raw json.RawMessage) (any, error) {
			var target target
			if err := jsonwire.StrictDecode(raw, &target); err != nil || !validID(target.RecordID) {
				return nil, fault.New("INVALID_ARGUMENT", "example.target")
			}
			return &recordWriter{tx: tx, appID: appID, recordID: target.RecordID}, nil
		},
	}}
}

type recordWriter struct {
	tx              storage.Tx
	appID, recordID string
}

func (w *recordWriter) Put(ctx context.Context, mutation RecordMutation, operationID string) (json.RawMessage, error) {
	if mutation.RecordID != w.recordID {
		return nil, fault.New("FORBIDDEN", "repository.target")
	}
	if !validID(mutation.RecordID) || !utf8.ValidString(mutation.Text) || len(mutation.Text) > 1024 || mutation.ExpectedRevision < 0 || mutation.ExpectedRevision == math.MaxInt64 {
		return nil, fault.New("INVALID_ARGUMENT", "example.mutation")
	}
	if err := writeRecord(ctx, w.tx, w.appID, plan{recordID: mutation.RecordID, text: mutation.Text, expected: mutation.ExpectedRevision}, operationID); err != nil {
		return nil, err
	}
	return json.Marshal(value{mutation.RecordID, mutation.Text, mutation.ExpectedRevision + 1})
}

// SQL and transaction-bearing repositories remain private to their owner.
func writeRecord(ctx context.Context, tx storage.Tx, appID string, p plan, operationID string) error {
	var result sql.Result
	var err error
	if p.expected == 0 {
		result, err = tx.Exec(ctx, `INSERT INTO example_transform_records(app_id,record_id,text,revision,last_operation_id) VALUES(?,?,?,1,?) ON CONFLICT(app_id,record_id) DO NOTHING`, appID, p.recordID, p.text, operationID)
	} else {
		result, err = tx.Exec(ctx, `UPDATE example_transform_records SET text=?,revision=revision+1,last_operation_id=? WHERE app_id=? AND record_id=? AND revision=?`, p.text, operationID, appID, p.recordID, p.expected)
	}
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fault.New("CONFLICT", "example.revision")
	}
	return nil
}
