//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	rec "fons.dev/fons/internal/recovery"
	"fons.dev/fons/internal/testdb"
)

func checkPublished(t *testing.T, dst RecoveryRequest, want RecoveryReport) {
	t.Helper()
	got := mustRecovery(t, "check-restore", dst)
	if !reflect.DeepEqual(want, got) {
		t.Fatal("publication report changed")
	}
}

func TestRecoveryPublication(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			root := t.TempDir()
			if driver == "postgres" {
				t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
			}
			cfg, err := Init(t.Context(), root, Config{App: "published", Driver: driver})
			if err != nil {
				t.Fatal(err)
			}
			host, stop := start(t, root, cfg)
			host.save("sealed", "0", "published")
			stop()
			r := backupRequest(t, root)
			base := mustRecovery(t, "backup", r)
			verify := verifyRequest(r, base.Pin)
			fresh := func() RecoveryRequest {
				if driver == "postgres" {
					t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
				}
				return newBranch(t, verify)
			}
			dst := fresh()
			report := mustRecovery(t, "restore", dst)
			checkPublished(t, dst, report)
			wrong := dst
			wrong.Operation = "other"
			refuse(t, "check-restore", wrong)
			wrong = dst
			wrong.Stopped = false
			refuse(t, "check-restore", wrong)
			for _, name := range []string{"workspace.json", "recovery.intent", "recovery.json", rec.PublicationName} {
				t.Run(name, func(t *testing.T) {
					path := filepath.Join(dst.Root, name)
					b := fileBytes(t, path)
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
					refuse(t, "check-restore", dst)
					missing(t, path)
					b[len(b)/2] ^= 1
					overwrite(t, path, b)
					refuse(t, "check-restore", dst)
					b[len(b)/2] ^= 1
					overwrite(t, path, b)
				})
			}
			checkPublished(t, dst, report)
			// This mutation changes neither ownership identity nor any reported count.
			// A repeated check must compare the entire target, including unreported data.
			dsn, kind := Location(dst.Root), "sqlite"
			if driver == "postgres" {
				dsn, kind = os.Getenv("FONS_PRIMARY"), "pgx"
			}
			db, err := sql.Open(kind, dsn)
			if err != nil {
				t.Fatal(err)
			}
			result, err := db.ExecContext(t.Context(), "UPDATE fons_ownership SET changed_at=changed_at+1")
			if e := db.Close(); err != nil || e != nil {
				t.Fatal(err, e)
			}
			if n, err := result.RowsAffected(); err != nil || n != 1 {
				t.Fatal("not changed", err)
			}
			if why := refuse(t, "check-restore", dst); why != "recovery.restored-content" {
				t.Fatal("missing full digest comparison", why)
			}
			mustRecovery(t, "verify", verify)
			dst = fresh()
			report = mustRecovery(t, "restore", dst)
			checkPublished(t, dst, report)
			_, stop = start(t, dst.Root, readConfig(t, dst.Root))
			refuse(t, "check-restore", dst)
			stop()
			refuse(t, "check-restore", dst)
			t.Logf("A11 publication driver=%s tamper=4 content=false repeated=true used=false", driver)
		})
	}
}
