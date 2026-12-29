package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/storage"
	fons "fons.dev/fons/sdk/go"
)

const maxBytes = 64 << 10

// Decode rejects unknown fields, duplicate keys and malformed Unicode.
func Decode(raw json.RawMessage, value any) error {
	if len(raw) > maxBytes || jsonwire.Decode(raw, value) != nil {
		return &fons.Error{Code: "INVALID_ARGUMENT", Message: "Invalid input"}
	}
	return nil
}

func ownerError(err error) error {
	var e *fons.Error
	if errors.As(err, &e) {
		switch e.Code {
		case "INVALID_ARGUMENT", "CONFLICT", "STALE_PLAN":
			return fault.New(e.Code, "owner.rejected")
		}
	}
	return err
}

// Queries get only a reader. Neither type exposes the transaction or lets a
// caller substitute a context to extend its lifetime.
type reader struct {
	mu  sync.Mutex
	ctx context.Context
	tx  storage.Tx
}

func (r *reader) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tx = nil
	r.ctx = nil
}

func single(s string) string {
	if len(s) > maxBytes || strings.ContainsAny(s, ";\x00") {
		return ""
	}
	word, _, _ := strings.Cut(strings.TrimSpace(s), " ")
	return strings.ToUpper(word)
}

func (r *reader) Scan(query string, args []any, dest ...any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tx == nil {
		return storage.ErrTransactionClosed
	}
	if single(query) != "SELECT" {
		return storage.ErrReadOnly
	}
	return r.tx.QueryRow(r.ctx, query, args...).Scan(dest...)
}

type writer struct{ *reader }

func (w writer) Exec(sql string, args ...any) (int64, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.tx == nil {
		return 0, storage.ErrTransactionClosed
	}
	switch single(sql) {
	case "INSERT", "DELETE", "UPDATE":
	default:
		return 0, fault.New("INVALID_ARGUMENT", "owner.statement")
	}
	result, err := w.tx.Exec(w.ctx, sql, args...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

type command struct {
	fons.Command
	owner string
}

func (c command) Declaration() core.Declaration {
	return core.Declaration{ID: c.ID, ContractVersion: c.Version, ModuleID: c.owner, ProviderID: c.owner, ExtensionID: c.ID, Access: c.Access, RetryWindowMS: c.RetryWindow.Milliseconds()}
}

func valid(raw json.RawMessage) bool { return len(raw) <= maxBytes && jsonwire.Validate(raw) == nil }

func (c command) ValidateTarget(raw json.RawMessage) (json.RawMessage, error) {
	if !valid(raw) {
		return nil, fault.New("INVALID_ARGUMENT", "owner.target")
	}
	target, err := c.Command.ValidateTarget(bytes.Clone(raw))
	if err != nil || !valid(target) {
		return nil, fault.New("INVALID_ARGUMENT", "owner.target")
	}
	return bytes.Clone(target), nil
}

func (c command) Validate(raw json.RawMessage) (core.Input, error) {
	if !valid(raw) {
		return core.Input{}, fault.New("INVALID_ARGUMENT", "owner.input")
	}
	in, err := c.Command.Validate(bytes.Clone(raw))
	if err != nil || !valid(in.Normalized) {
		return core.Input{}, fault.New("INVALID_ARGUMENT", "owner.input")
	}
	target, err := c.ValidateTarget(in.Target)
	if err != nil {
		return core.Input{}, err
	}
	return core.Input{Normalized: bytes.Clone(in.Normalized), Target: target}, nil
}

func (c command) Query(ctx context.Context, reads core.ReadServices, target json.RawMessage) (json.RawMessage, error) {
	return reads.Query(ctx, c.QueryID, target)
}

func (c command) Plan(ctx context.Context, reads core.ReadServices, in core.Input) (any, error) {
	// Planning must never mutate a previously authorized scope or digest.
	p, err := c.Command.Plan(ctx, fons.Input{Normalized: bytes.Clone(in.Normalized), Target: bytes.Clone(in.Target)}, func(ctx context.Context, target json.RawMessage) (json.RawMessage, error) {
		return c.Query(ctx, reads, target)
	})
	return p, ownerError(err)
}

type bound struct {
	target json.RawMessage
	tx     storage.Tx
}

func (c command) Commit(ctx context.Context, repos core.TxRepositories, plan any, op string) (json.RawMessage, error) {
	v, err := repos.Repository(c.owner, c.ID)
	if err != nil {
		return nil, err
	}
	repo := v.(bound)
	r := &reader{ctx: ctx, tx: repo.tx}
	defer r.close()
	value, err := c.Repository.Apply(ctx, writer{r}, fons.Change{OperationID: op, Target: bytes.Clone(repo.target), Plan: plan})
	if err != nil {
		return nil, ownerError(err)
	}
	if len(value) > maxBytes {
		return nil, fault.New("RESOURCE_EXHAUSTED", "owner.output")
	}
	return bytes.Clone(value), nil
}

func (c command) options(policy core.Policy) core.Options {
	return core.Options{
		IdempotencyScope: scopeID, Policy: policy,
		Queries: []core.QueryBinding{{
			ID: c.QueryID, Owner: c.owner,
			Validate: func(raw json.RawMessage) (json.RawMessage, json.RawMessage, error) {
				t, err := c.ValidateTarget(raw)
				return t, t, err
			},
			Read: func(ctx context.Context, tx storage.Tx, _ string, input json.RawMessage) (json.RawMessage, error) {
				r := &reader{ctx: ctx, tx: tx}
				defer r.close()
				value, err := c.Repository.Project(ctx, r, bytes.Clone(input))
				if err != nil {
					return nil, ownerError(err)
				}
				if len(value) > maxBytes {
					return nil, fault.New("RESOURCE_EXHAUSTED", "owner.output")
				}
				return bytes.Clone(value), nil
			},
		}},
		Repositories: []core.RepositoryBinding{{
			ID: c.ID, Owner: c.owner,
			Bind: func(_ context.Context, tx storage.Tx, _ string, target json.RawMessage) (any, error) {
				return bound{target, tx}, nil
			},
		}},
	}
}
