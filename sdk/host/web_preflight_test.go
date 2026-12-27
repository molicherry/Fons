//go:build fons_web && (linux || windows)

package host

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"fons.dev/fons/internal/plugin/react"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
	fons "fons.dev/fons/sdk/go"
)

// The transport lifetime is attached before workers start. An unexpected
// Canceled from a live worker must terminate that lifetime and block even
// calls that would otherwise be handled entirely by the Web server.
func TestWebWorkerFailure(t *testing.T) {
	ctx := t.Context()
	c := tiny(t)
	var scope fons.Scope
	c.Modules[0].Start = func(_ context.Context, s fons.Scope) error {
		scope = s
		return nil
	}
	i, err := register(c)
	if err != nil {
		t.Fatal(err)
	}
	// Isolate the admission boundary from the bundle and registry cases.
	w := &Web{requests: make(chan struct{}, 1)}
	i.attach = func(_ context.Context, h *Host) error {
		w.host = h
		w.lifetime, h.interrupt = context.WithCancel(context.Background())
		return nil
	}
	h, err := open(ctx, c, i)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close(ctx)
	if err := scope.Go("transport", func(context.Context) error { return context.Canceled }); err != nil {
		t.Fatal(err)
	}
	select {
	case <-w.lifetime.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("Web lifetime survived worker failure")
	}
	response := httptest.NewRecorder()
	w.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusServiceUnavailable || response.Body.Len() != 0 {
		t.Fatal("new Web request admitted after worker failure")
	}
	_, err = w.Issue(ctx, "editor", "editor")
	checkCode(t, err, "NOT_READY")
	checkCode(t, w.Revoke(ctx, "session"), "NOT_READY")
	checkCode(t, h.Close(ctx), "INTERNAL")
}

func TestWebUpgradePreflight(t *testing.T) {
	c := tiny(t)
	c.Modules[0].Commands = []fons.Command{{
		ID: "fixture.put", QueryID: "fixture.get", Version: "1.0.0", Access: "deployment", RetryWindow: time.Hour,
		Validate:       func(json.RawMessage) (fons.Input, error) { return fons.Input{}, nil },
		ValidateTarget: func(b json.RawMessage) (json.RawMessage, error) { return b, nil },
		Plan:           func(context.Context, fons.Input, fons.Lookup) (any, error) { return nil, nil },
		Repository: fons.Repository{
			Project: func(context.Context, fons.Reader, json.RawMessage) (json.RawMessage, error) { return nil, nil },
			Apply:   func(context.Context, fons.Writer, fons.Change) (json.RawMessage, error) { return nil, nil },
		},
	}}
	c = upgradeFixture(t, c)
	c.Modules[0].Migrations = []string{"CREATE TABLE stale_web_change(id INTEGER PRIMARY KEY)"}
	pin := "sha256:" + strings.Repeat("3", 64)
	options := WebOptions{
		Address: "127.0.0.1:8080", Command: "fixture.put", Slot: "fixture.slot",
		PluginID: "fixture.ui", Runtime: pin, Plugin: pin, Expected: 1,
	}
	reject := func() {
		t.Helper()
		h, _, err := OpenWeb(t.Context(), c, options)
		if h != nil {
			_ = h.Close(t.Context())
			t.Fatal("opened stale Web revision")
		}
		verifyUntouched(t, c, "stale_web_change")
		checkCode(t, err, "CONFLICT")
	}
	reject() // headless before first activation
	// Add an existing, consistent activation at revision two. No bundles
	// are needed: the conflict must precede registry installation.
	ctx := t.Context()
	db, err := sqlite.Open(ctx, c.Database, c.AppID, false)
	if err != nil {
		t.Fatal(err)
	}
	epoch := db.Ownership().HostEpoch
	if err = db.Migrate(ctx, epoch, append(sqlite.ControlMigrations(), react.Migrations()...)); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	err = db.Write(ctx, epoch, func(ctx context.Context, tx storage.Tx) error {
		if _, e := tx.Exec(ctx, `INSERT INTO plugin_releases(app_id,plugin_id,release,version,manifest_json,integrity_json,artifact_ref,source_policy_ref,published_at)
 VALUES(?,?,?,'1.0.0','{}','{}',?,'local-pinned',1)`, c.AppID, options.PluginID, pin, pin[7:]); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, `INSERT INTO plugin_activations(app_id,plugin_id,selected_release,desired,revision,updated_at) VALUES(?,?,?,'enabled',2,1)`, c.AppID, options.PluginID, pin); e != nil {
			return e
		}
		_, e := tx.Exec(ctx, `INSERT INTO extension_bindings(app_id,extension_id,contract_version,provider_id,revision,updated_at) VALUES(?,?,'1.0.0',?,2,1)`, c.AppID, options.Slot, options.PluginID)
		return e
	})
	if e := db.Close(); err != nil || e != nil {
		t.Fatal(err, e)
	}
	reject()
}
