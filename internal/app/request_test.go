package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fons.dev/fons/internal/controlwire"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/local"
)

func TestLostControlConfirmationPreservesOriginalOperation(t *testing.T) {
	for _, method := range []string{"command.invoke", "module.set", "database.migrate", "plugin.apply", "host.status"} {
		t.Run(method, func(t *testing.T) {
			dir, err := os.MkdirTemp("", "f1-rpc-")
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(dir)
			dbPath := filepath.Join(dir, "db.sqlite")
			config := filepath.Join(dir, "fons.json")
			data, _ := json.Marshal(Config{BootstrapVersion, "test-app", "sqlite", dbPath})
			if err = os.WriteFile(config, data, 0600); err != nil {
				t.Fatal(err)
			}
			lock, err := local.Acquire(dbPath)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Close()
			listener, err := lock.Listen()
			if err != nil {
				t.Fatal(err)
			}
			peerDone := make(chan error, 1)
			go func() {
				c, e := listener.Accept()
				if e != nil {
					peerDone <- e
					return
				}
				defer c.Close()
				_, e = controlwire.ReadFrame(c)
				peerDone <- e
			}()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_, err = Request(ctx, config, method, map[string]string{"operation_id": "original-id"})
			if err == nil {
				t.Fatal("missing response accepted as confirmed")
			}
			if e := <-peerDone; e != nil {
				t.Fatal(e)
			}
			var public *fault.Error
			if method == "host.status" {
				if errors.As(err, &public) && public.Code == "COMMIT_UNKNOWN" {
					t.Fatal("read-only request cannot have unknown commit")
				}
				return
			}
			if !errors.As(err, &public) || public.Code != "COMMIT_UNKNOWN" || public.Retry != "reconcile" || public.OperationID != "original-id" {
				t.Fatalf("outcome classification: %+v", err)
			}
		})
	}
}
