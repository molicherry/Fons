// Releasebook tracks observations of CI runs for molicherry/Fons.
// It never publishes software or changes the result of a workflow.
package main

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	fons "fons.dev/fons/sdk/go"
	"fons.dev/fons/sdk/host"
)

const (
	intake    = "ledger.intake"
	reviewRun = "ledger.review"
	get       = "ledger.get"
	audit     = "ledger.audit"
)

type artifact struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	SHA  string `json:"sha256"`
}

type observation struct {
	ID         string     `json:"run_id"`
	Workflow   string     `json:"workflow"`
	Commit     string     `json:"commit"`
	Conclusion string     `json:"conclusion"`
	Jobs       []string   `json:"jobs"`
	Artifacts  []artifact `json:"artifacts"`
}

type decision struct {
	ID       string `json:"run_id"`
	Expected string `json:"expected_revision"`
	Evidence string `json:"evidence_sha256"`
	State    string `json:"state"`
	Reason   string `json:"reason"`
}

type target struct {
	ID    string `json:"run_id,omitempty"`
	State string `json:"state,omitempty"`
	After string `json:"after,omitempty"`
}

var (
	number = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)
	digest = regexp.MustCompile(`^[a-f0-9]{64}$`)
	commit = regexp.MustCompile(`^[a-f0-9]{40}$`)
	label  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._ /()-]{0,119}$`)
)

func invalid() error { return &fons.Error{Code: "INVALID_ARGUMENT"} }

func (o observation) valid() bool {
	if !number.MatchString(o.ID) || !label.MatchString(o.Workflow) || !commit.MatchString(o.Commit) ||
		(o.Conclusion != "success" && o.Conclusion != "failure" && o.Conclusion != "cancelled") ||
		len(o.Jobs) < 1 || len(o.Jobs) > 16 || o.Artifacts == nil || len(o.Artifacts) > 16 {
		return false
	}
	jobs := map[string]bool{}
	for _, job := range o.Jobs {
		if !number.MatchString(job) || jobs[job] {
			return false
		}
		jobs[job] = true
	}
	ids := map[string]bool{}
	for _, a := range o.Artifacts {
		if !number.MatchString(a.ID) || ids[a.ID] || !label.MatchString(a.Name) || !digest.MatchString(a.SHA) {
			return false
		}
		ids[a.ID] = true
	}
	return true
}

func scope(raw json.RawMessage) (json.RawMessage, error) {
	var t target
	if host.Decode(raw, &t) != nil {
		return nil, invalid()
	}
	if t.ID != "" {
		if !number.MatchString(t.ID) || t.State != "" || t.After != "" {
			return nil, invalid()
		}
	} else if (t.State != "pending" && t.State != "confirmed" && t.State != "flagged") || t.After != "" && !number.MatchString(t.After) {
		return nil, invalid()
	}
	return json.Marshal(t)
}

func normalized(id string, item any) (fons.Input, error) {
	v, err := json.Marshal(item)
	if err != nil {
		return fons.Input{}, err
	}
	t, _ := json.Marshal(target{ID: id})
	return fons.Input{Normalized: v, Target: t}, nil
}

func validateIntake(b json.RawMessage) (fons.Input, error) {
	var o observation
	if host.Decode(b, &o) != nil || !o.valid() {
		return fons.Input{}, invalid()
	}
	return normalized(o.ID, o)
}

func validateReview(b json.RawMessage) (fons.Input, error) {
	var d decision
	if host.Decode(b, &d) != nil || !number.MatchString(d.ID) || !digest.MatchString(d.Evidence) || d.Expected != "1" ||
		d.State != "confirmed" && d.State != "flagged" || len(d.Reason) > 256 || strings.TrimSpace(d.Reason) == "" || strings.ContainsRune(d.Reason, 0) {
		return fons.Input{}, invalid()
	}
	return normalized(d.ID, d)
}

func plan[T any](_ context.Context, in fons.Input, _ fons.Lookup) (any, error) {
	var v T
	if err := host.Decode(in.Normalized, &v); err != nil {
		return nil, err
	}
	return v, nil
}

func modules(revision uint32) []fons.Module {
	migrations := []string{schema}
	if revision >= 2 {
		migrations = append(migrations, queueIndex)
	}
	return []fons.Module{{ID: "ledger", Version: "1.0.0", Migrations: migrations, Commands: []fons.Command{
		{ID: intake, QueryID: get, Version: "1.0.0", Access: "deployment", RetryWindow: 24 * time.Hour,
			Validate: validateIntake, ValidateTarget: scope, Plan: plan[observation], Repository: fons.Repository{Project: projection, Apply: apply}},
		{ID: reviewRun, QueryID: audit, Version: "1.0.0", Access: "deployment", RetryWindow: 24 * time.Hour,
			Validate: validateReview, ValidateTarget: scope, Plan: plan[decision], Repository: fons.Repository{Project: events, Apply: apply}},
	}}}
}
