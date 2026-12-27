// Notebook is a standalone consumer of the public assembly preview.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	fons "fons.dev/fons/sdk/go"
	"fons.dev/fons/sdk/host"
)

const (
	// Revision 4 updates the executable and SDK while retaining the three migrations.
	appRevision = 4
	requiredSDK = "go/preview.2"
	put         = "example.transform.put"
	get         = "example.workspace.get"
	batch       = "notes.batch"
	trim        = "notes.trim"
)

const journal = `CREATE TABLE notebook_entries(
 item TEXT NOT NULL,
 revision INTEGER NOT NULL CHECK(revision>0),
 body TEXT NOT NULL,
 operation_id TEXT NOT NULL,
 PRIMARY KEY(item,revision)
)`

const searchable = `ALTER TABLE notebook_entries ADD COLUMN body_bytes INTEGER GENERATED ALWAYS AS (length(CAST(body AS BLOB))) VIRTUAL;
CREATE INDEX notebook_latest ON notebook_entries(item,revision DESC,body)`

// With one item fixed SQLite can walk the primary key backwards. The previous
// migration duplicated 1 KiB bodies into overflow pages. Preserve its checksum.
const compact = `DROP INDEX notebook_latest`

type target struct {
	ID string `json:"record_id"`
}
type entry struct {
	ID       string  `json:"record_id"`
	Expected string  `json:"expected_revision"`
	Text     *string `json:"text"`
}
type record struct {
	ID       string `json:"record_id"`
	Text     string `json:"text"`
	Revision int64  `json:"revision,string"`
}
type prune struct {
	ID   string `json:"record_id"`
	Keep int    `json:"keep"`
}

func invalid() error         { return &fons.Error{Code: "INVALID_ARGUMENT"} }
func validID(id string) bool { return id != "" && len(id) <= 255 && !strings.ContainsRune(id, 0) }

func scope(raw json.RawMessage) (json.RawMessage, error) {
	var v target
	if host.Decode(raw, &v) != nil || !validID(v.ID) {
		return nil, invalid()
	}
	return json.Marshal(v)
}
func decodeEntry(v entry) error {
	n, err := strconv.ParseInt(v.Expected, 10, 64)
	if !validID(v.ID) || v.Text == nil || len(*v.Text) > 1024 || err != nil || n < 0 || n == math.MaxInt64 || strconv.FormatInt(n, 10) != v.Expected {
		return invalid()
	}
	return nil
}
func input(data, resource any) (fons.Input, error) {
	v, err := json.Marshal(data)
	if err != nil {
		return fons.Input{}, err
	}
	t, err := json.Marshal(resource)
	return fons.Input{Normalized: v, Target: t}, err
}

func readEntry(r fons.Reader, id string) (record, error) {
	v := record{ID: id}
	err := r.Scan("SELECT body,revision FROM notebook_entries WHERE item=? ORDER BY revision DESC LIMIT 1", []any{id}, &v.Text, &v.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return v, err
}

func project(_ context.Context, r fons.Reader, raw json.RawMessage) (json.RawMessage, error) {
	var t target
	if err := host.Decode(raw, &t); err != nil {
		return nil, err
	}
	v, err := readEntry(r, t.ID)
	if err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

// Preserve previous revisions. The comparison and append are one statement.
func appendEntry(w fons.Writer, op, id string, e entry) (record, error) {
	if e.ID != id {
		return record{}, invalid()
	}
	rev, err := strconv.ParseInt(e.Expected, 10, 64)
	if err != nil {
		return record{}, err
	}
	text := []byte(strings.Trim(*e.Text, " "))
	for i, b := range text {
		if 'a' <= b && b <= 'z' {
			text[i] = b - 32
		}
	}
	row := record{id, string(text), rev + 1}
	n, err := w.Exec(`INSERT INTO notebook_entries(item,revision,body,operation_id)
 SELECT ?,?,?,? WHERE COALESCE((SELECT MAX(revision) FROM notebook_entries WHERE item=?),0)=?`, id, row.Revision, row.Text, op, id, rev)
	if err != nil {
		return record{}, err
	}
	if n != 1 {
		return record{}, &fons.Error{Code: "CONFLICT"}
	}
	return row, nil
}

func single() fons.Command {
	return fons.Command{
		ID: put, QueryID: get, Version: "1.0.0", Access: "deployment", RetryWindow: time.Hour,
		Validate: func(raw json.RawMessage) (fons.Input, error) {
			var v entry
			if host.Decode(raw, &v) != nil || decodeEntry(v) != nil {
				return fons.Input{}, invalid()
			}
			return input(v, target{v.ID})
		}, ValidateTarget: scope,
		Plan: func(_ context.Context, in fons.Input, _ fons.Lookup) (any, error) {
			var v entry
			err := host.Decode(in.Normalized, &v)
			return v, err
		},
		Repository: fons.Repository{
			Project: project,
			Apply: func(_ context.Context, w fons.Writer, change fons.Change) (json.RawMessage, error) {
				var t target
				if err := host.Decode(change.Target, &t); err != nil {
					return nil, err
				}
				row, err := appendEntry(w, change.OperationID, t.ID, change.Plan.(entry))
				if err != nil {
					return nil, err
				}
				return json.Marshal(row)
			},
		},
	}
}

type entries struct {
	Items []entry `json:"items"`
}
type targets struct {
	IDs []string `json:"ids"`
}

func listTarget(raw json.RawMessage) (json.RawMessage, error) {
	var t targets
	if host.Decode(raw, &t) != nil || len(t.IDs) == 0 || len(t.IDs) > 8 {
		return nil, invalid()
	}
	seen := map[string]bool{}
	for _, id := range t.IDs {
		if !validID(id) || seen[id] {
			return nil, invalid()
		}
		seen[id] = true
	}
	return json.Marshal(t)
}
func batchCommand() fons.Command {
	return fons.Command{
		ID: batch, QueryID: "notes.list", Version: "1.0.0", Access: "deployment", RetryWindow: time.Hour,
		Validate: func(raw json.RawMessage) (fons.Input, error) {
			var v entries
			if host.Decode(raw, &v) != nil || len(v.Items) == 0 || len(v.Items) > 8 {
				return fons.Input{}, invalid()
			}
			var t targets
			for _, item := range v.Items {
				if err := decodeEntry(item); err != nil {
					return fons.Input{}, err
				}
				t.IDs = append(t.IDs, item.ID)
			}
			return input(v, t)
		},
		ValidateTarget: listTarget,
		Plan: func(_ context.Context, in fons.Input, _ fons.Lookup) (any, error) {
			var v entries
			err := host.Decode(in.Normalized, &v)
			return v.Items, err
		},
		Repository: fons.Repository{
			Project: func(_ context.Context, r fons.Reader, raw json.RawMessage) (json.RawMessage, error) {
				var t targets
				if err := host.Decode(raw, &t); err != nil {
					return nil, err
				}
				var rows []record
				for _, id := range t.IDs {
					row, err := readEntry(r, id)
					if err != nil {
						return nil, err
					}
					rows = append(rows, row)
				}
				return json.Marshal(rows)
			},
			Apply: func(_ context.Context, w fons.Writer, change fons.Change) (json.RawMessage, error) {
				var t targets
				if err := host.Decode(change.Target, &t); err != nil {
					return nil, err
				}
				list := change.Plan.([]entry)
				if len(t.IDs) != len(list) {
					return nil, invalid()
				}
				var rows []record
				for i, item := range list {
					row, err := appendEntry(w, change.OperationID, t.IDs[i], item)
					if err != nil {
						return nil, err
					}
					rows = append(rows, row)
				}
				return json.Marshal(rows)
			},
		},
	}
}

// Read the current head in planning. A concurrent edit invalidates this
// decision. Retain at least one revision to preserve the owner's CAS.
func retention() fons.Command {
	return fons.Command{
		ID: trim, QueryID: "notes.head", Version: "1.0.0", Access: "deployment", RetryWindow: time.Hour,
		Validate: func(raw json.RawMessage) (fons.Input, error) {
			var v prune
			if host.Decode(raw, &v) != nil || !validID(v.ID) || v.Keep < 1 || v.Keep > 1000 {
				return fons.Input{}, invalid()
			}
			return input(v, target{v.ID})
		}, ValidateTarget: scope,
		Plan: func(ctx context.Context, in fons.Input, lookup fons.Lookup) (any, error) {
			var v prune
			if err := host.Decode(in.Normalized, &v); err != nil {
				return nil, err
			}
			data, err := lookup(ctx, in.Target)
			if err != nil {
				return nil, err
			}
			var head record
			if err = host.Decode(data, &head); err != nil {
				return nil, err
			}
			return head.Revision - int64(v.Keep), nil
		},
		Repository: fons.Repository{
			Project: project,
			Apply: func(_ context.Context, w fons.Writer, change fons.Change) (json.RawMessage, error) {
				var t target
				if err := host.Decode(change.Target, &t); err != nil {
					return nil, err
				}
				n, err := w.Exec("DELETE FROM notebook_entries WHERE item=? AND revision<=?", t.ID, change.Plan.(int64))
				if err != nil {
					return nil, err
				}
				return json.Marshal(map[string]string{"deleted": strconv.FormatInt(n, 10)})
			},
		},
	}
}

func modules() []fons.Module {
	return []fons.Module{
		{ID: "notes", Version: "1.0.0", Requires: []fons.Dependency{{ID: "catalog", Version: "1.0.0"}},
			Migrations: []string{journal, searchable, compact}, Commands: []fons.Command{single(), batchCommand(), retention()}},
		{ID: "catalog", Version: "1.0.0", Migrations: []string{`CREATE TABLE catalog_labels(name TEXT PRIMARY KEY,caption TEXT NOT NULL);
INSERT INTO catalog_labels VALUES('todo','Next')`}},
	}
}
