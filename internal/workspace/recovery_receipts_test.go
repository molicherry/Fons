//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

func TestRecoveryReceiptHistory(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			ctx := t.Context()
			if driver == "postgres" {
				t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
			}
			root := t.TempDir()
			cfg, e := Init(ctx, root, Config{App: "audit", Driver: driver})
			if e != nil {
				t.Fatal(e)
			}
			o, stop := start(t, root, cfg)
			// Include escaped and non-ASCII bytes in a valid target and result.
			o.save("标题\"<&🐈", "0", strings.Repeat("<", 1024))
			old := o.save("doc", "0", "previous")
			o.save("doc", "1", "middle")
			o.save("doc", "2", "latest")
			stop()
			req := backupRequest(t, root)
			good := mustRecovery(t, "backup", req)
			if good.Databases[0].Receipts != 4 {
				t.Fatal("receipt count")
			}
			for _, tc := range []struct{ name, change string }{
				{"target", `target_scope_json='{"record_id":"absent"}'`},
				{"result", `result_json='{"record_id":"other","text":"PREVIOUS","revision":"1"}'`},
				{"duplicate", `result_json='{"record_id":"doc","text":"PREVIOUS","revision":"2"}'`},
				{"version", `result_contract='unrecognized'`},
				{"retention", `retain_until=retain_until-1`},
				{"generation", `source_generation='invalid'`},
				{"timestamp", `issued_at=issued_at+1`},
				{"digest", `request_digest='zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz'`},
			} {
				t.Run(tc.name, func(t *testing.T) {
					if driver == "postgres" {
						t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
					}
					dst := newBranch(t, verifyRequest(req, good.Pin))
					mustRecovery(t, "restore", dst)
					h, closeHost := start(t, dst.Root, readConfig(t, dst.Root))
					err := h.h.primary.Update(t.Context(), func(c context.Context, tx storage.Tx) error {
						res, err := tx.Exec(c, "UPDATE fons_command_receipts SET "+tc.change+" WHERE operation_id=?", old["operation_id"])
						if err != nil {
							return err
						}
						if n, e := res.RowsAffected(); e != nil || n != 1 {
							t.Fatal("bad mutation", n, e)
						}
						return nil
					})
					// The table itself rejects illegal hexadecimal before it
					// can reach the offline reader. Check the exact constraint.
					if tc.name == "digest" {
						var pg *pgconn.PgError
						var sq interface{ Code() int }
						if driver == "postgres" && errors.As(err, &pg) && pg.Code == "23514" ||
							driver == "sqlite" && errors.As(err, &sq) && sq.Code() == 275 {
							return
						}
						t.Fatal("digest constraint", err)
					}
					if err != nil {
						t.Fatal(err)
					}
					if h.call("record.get", args{"record_id": "doc"})["revision"] != "3" {
						t.Fatal("latest changed")
					}
					closeHost()
					bad := backupRequest(t, dst.Root)
					if reason := refuse(t, "backup", bad); !strings.HasPrefix(reason, "recovery.receipt-") {
						t.Fatal(reason)
					}
					missing(t, filepath.Join(bad.Bundle, "manifest.json"))
				})
			}
		})
	}
}
