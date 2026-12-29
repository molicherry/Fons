package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"fons.dev/fons/sdk/host"
)

// operate is an optional operator interface to exactly the same Host calls as
// the pipe. No file paths, role names or credentials come from command flags.
func operate(ctx context.Context, h *host.Host, args []string, in io.Reader, out io.Writer) error {
	ctx = context.WithValue(ctx, credential{}, os.Getenv("FONS_CALLER_TOKEN"))
	send := json.NewEncoder(out).Encode
	query := func(name string, t target) (json.RawMessage, error) {
		raw, err := json.Marshal(t)
		if err != nil {
			return nil, err
		}
		return h.Query(ctx, name, raw)
	}
	printView := func(name string, t target) error {
		raw, err := query(name, t)
		if err != nil {
			return err
		}
		return send(raw)
	}
	if len(args) == 0 {
		return invalid()
	}
	switch args[0] {
	case "queue":
		if len(args) < 2 || len(args) > 3 {
			return invalid()
		}
		t := target{State: args[1]}
		if len(args) == 3 {
			t.After = args[2]
		}
		return printView(get, t)
	case "show", "audit":
		if len(args) != 2 || !number.MatchString(args[1]) {
			return invalid()
		}
		name := get
		if args[0] == "audit" {
			name = audit
		}
		return printView(name, target{ID: args[1]})
	case "import", "review":
		if len(args) != 1 {
			return invalid()
		}
	default:
		return invalid()
	}
	data, err := io.ReadAll(io.LimitReader(in, 65537))
	if err != nil || len(data) > 65536 {
		return invalid()
	}
	submit := func(name, id string, input json.RawMessage) error {
		op, err := h.NewOperation(ctx, name, input)
		if err != nil {
			return err
		}
		if name == intake {
			current, err := query(get, target{ID: id})
			if err != nil {
				return err
			}
			var v summary
			if err = host.Decode(current, &v); err != nil {
				return err
			}
			if v.Revision != 0 {
				if v.Evidence != fmt.Sprintf("%x", sha256.Sum256(input)) {
					return fmt.Errorf("run content mismatch")
				}
				return send(map[string]string{"run_id": id, "state": "unchanged", "evidence_sha256": v.Evidence})
			}
		}
		// Emit the operation ID before submitting, so a lost reply can be checked.
		if err = send(map[string]string{"run_id": id, "operation_id": op, "state": "allocated"}); err != nil {
			return err
		}
		receipt, err := h.Invoke(ctx, name, op, input)
		if err != nil {
			return err
		}
		return send(receipt)
	}
	if args[0] == "review" {
		var d decision
		if host.Decode(data, &d) != nil {
			return invalid()
		}
		return submit(reviewRun, d.ID, data)
	}
	var rows []observation
	if host.Decode(data, &rows) != nil || len(rows) < 1 || len(rows) > 128 {
		return invalid()
	}
	seen := map[string]bool{}
	for _, row := range rows {
		if !row.valid() || seen[row.ID] {
			return invalid()
		}
		seen[row.ID] = true
	}
	// Import one run at a time. A conflict stops the batch. Retrying identical
	// input skips matching rows, including runs reviewed since the first attempt.
	for _, row := range rows {
		raw, err := json.Marshal(row)
		if err != nil {
			return err
		}
		if err = submit(intake, row.ID, raw); err != nil {
			return err
		}
	}
	return nil
}
