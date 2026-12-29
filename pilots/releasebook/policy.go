package main

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"os"

	fons "fons.dev/fons/sdk/go"
	"fons.dev/fons/sdk/host"
)

// Two separate local roles. The client cannot submit an actor or authorize a
// release. The reviewer only classifies an existing observation.
func policy(c *host.Config, check bool) error {
	in, review := os.Getenv("FONS_INTAKE_TOKEN"), os.Getenv("FONS_REVIEW_TOKEN")
	valid := func(s string) bool {
		b, err := hex.DecodeString(s)
		return err == nil && len(b) == 32 && hex.EncodeToString(b) == s
	}
	if !check && (!valid(in) || !valid(review) || in == review) {
		return errors.New("separate credentials required")
	}
	c.Authenticate = func(ctx context.Context) (fons.Principal, error) {
		key, _ := ctx.Value(credential{}).(string)
		if !check && subtle.ConstantTimeCompare([]byte(key), []byte(in)) == 1 {
			return fons.Principal{Name: "ci-import", Role: "intake"}, nil
		}
		if !check && subtle.ConstantTimeCompare([]byte(key), []byte(review)) == 1 {
			return fons.Principal{Name: "local-review", Role: "reviewer"}, nil
		}
		return fons.Principal{}, &fons.Error{Code: "UNAUTHENTICATED"}
	}
	c.Authorize = func(_ context.Context, p fons.Principal, a fons.Action) error {
		if p.Role != "reviewer" && p.Role != "intake" {
			return errors.New("unknown role")
		}
		if a.Kind == "query" || a.Kind == "result" {
			return nil
		}
		if a.Kind == "command" && (a.Command == intake && p.Role == "intake" || a.Command == reviewRun && p.Role == "reviewer") {
			return nil
		}
		return errors.New("denied")
	}
	return nil
}
