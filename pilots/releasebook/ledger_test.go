package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	fons "fons.dev/fons/sdk/go"
	"fons.dev/fons/sdk/host"
)

func TestLedger(t *testing.T) {
	input, err := os.ReadFile("observations.json")
	if err != nil {
		t.Fatal(err)
	}
	var runs []observation
	if json.Unmarshal(input, &runs) != nil || len(runs) != 12 {
		t.Fatal("expected twelve public CI observations")
	}
	for _, v := range runs {
		if !v.valid() {
			t.Fatal(v.ID)
		}
	}
	key, review := strings.Repeat("f", 64), strings.Repeat("d", 64)
	t.Setenv("FONS_INTAKE_TOKEN", key)
	t.Setenv("FONS_REVIEW_TOKEN", review)
	var p project
	if err = host.Decode(metadata, &p); err != nil {
		t.Fatal(err)
	}
	c := host.Config{AppID: p.ID, Revision: p.Revision, SDK: fons.SDK, Database: filepath.Join(t.TempDir(), "trial.db"), Create: true, Modules: modules(p.Revision)}
	if err = policy(&c, false); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	h, err := host.Open(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := h.Close(ctx); err != nil {
			t.Error(err)
		}
	}()
	do := func(name, token string, data any, want string) summary {
		t.Helper()
		user := context.WithValue(ctx, credential{}, token)
		b, _ := json.Marshal(data)
		op, err := h.NewOperation(user, name, b)
		var result fons.Result
		if err == nil {
			result, err = h.Invoke(user, name, op, b)
		}
		if want != "" {
			var e *fons.Error
			if !errors.As(err, &e) || e.Code != want {
				t.Fatalf("expected %s got %v", want, err)
			}
			return summary{}
		}
		var s summary
		if err != nil || json.Unmarshal(result.Value, &s) != nil {
			t.Fatalf("%s %v", name, err)
		}
		return s
	}
	inputRun := runs[0]
	inputRun.Conclusion = "failure"
	do(intake, review, inputRun, "FORBIDDEN")
	s := do(intake, key, inputRun, "")
	d := decision{inputRun.ID, "1", s.Evidence, "confirmed", "check outcome"}
	do(reviewRun, review, d, "CONFLICT")
	d.State = "flagged"
	do(reviewRun, key, d, "FORBIDDEN")
	if do(reviewRun, review, d, "").Revision != 2 {
		t.Fatal("review")
	}
	do(reviewRun, review, d, "CONFLICT")
	do(intake, key, inputRun, "CONFLICT")
	data, err := h.Query(context.WithValue(ctx, credential{}, key), audit, json.RawMessage(`{"run_id":"52442317141"}`))
	var log struct {
		Events []map[string]string `json:"events"`
	}
	if err != nil || json.Unmarshal(data, &log) != nil || len(log.Events) != 2 || log.Events[1]["state"] != "flagged" {
		t.Fatalf("events %s %v", data, err)
	}
}

func TestRejectAmbiguousInput(t *testing.T) {
	if _, err := validateIntake([]byte(`{"run_id":"1","run_id":"2"}`)); err == nil {
		t.Fatal("duplicate key")
	}
	if _, err := scope([]byte(`{"run_id":"1","state":"pending"}`)); err == nil {
		t.Fatal("mixed scope")
	}
	if _, err := validateReview([]byte(`{"run_id":"1","expected_revision":"1","evidence_sha256":"x","state":"confirmed","reason":"bad"}`)); err == nil {
		t.Fatal("malformed digest")
	}
}
