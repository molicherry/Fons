package sqlite

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"fons.dev/fons/internal/storage"
)

// The Windows drive vectors execute on Linux too. Cross-building the adapter
// alone cannot establish that its runtime URI has an empty authority.
func TestFileURLHasNoDriveAuthorityAndEscapesPathOnce(t *testing.T) {
	for _, tc := range []struct{ path, want string }{
		{"C:/app.sqlite", "file:///C:/app.sqlite"},
		{"c:/dir with space/a#?%.sqlite", "file:///c:/dir%20with%20space/a%23%3F%25.sqlite"},
		{"/tmp/app.sqlite", "file:///tmp/app.sqlite"},
		{"/tmp/dir with space/a#?%.sqlite", "file:///tmp/dir%20with%20space/a%23%3F%25.sqlite"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			u := FileURL(filepath.FromSlash(tc.path))
			if got := u.String(); got != tc.want {
				t.Fatalf("file URI=%q want %q", got, tc.want)
			}
			parsed, err := url.Parse(u.String())
			if err != nil || parsed.Host != "" || parsed.Scheme != "file" || parsed.RawQuery != "" || parsed.Fragment != "" {
				t.Fatalf("filesystem path became URI authority/options/fragment: %+v err=%v", parsed, err)
			}
			q := u.Query()
			q.Set("mode", "ro")
			u.RawQuery = q.Encode()
			parsed, err = url.Parse(u.String())
			if err != nil || parsed.Query().Get("mode") != "ro" || len(parsed.Query()) != 1 || parsed.Fragment != "" {
				t.Fatalf("file path corrupted SQLite query options: %+v err=%v", parsed, err)
			}
		})
	}
}

func TestSQLiteFileURLSpecialCharactersOpenAndPreflight(t *testing.T) {
	ctx := context.Background()
	// All characters in this filename are legal on Windows and POSIX.
	path := filepath.Join(t.TempDir(), "app with space#%.sqlite")
	db, err := Open(ctx, path, "uri-test", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, db.Ownership().HostEpoch, []storage.Migration{{Owner: "uri-test", ID: "0001", SQL: "CREATE TABLE uri_facts(value TEXT); INSERT INTO uri_facts VALUES('retained')"}}); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("adapter did not create the exact requested path: %v", err)
	}
	// Reopening passes through read-only preflight as well as the normal DSN.
	db, err = Open(ctx, path, "uri-test", false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	err = db.Read(ctx, func(ctx context.Context, tx storage.Tx) error {
		var value string
		if err := tx.QueryRow(ctx, "SELECT value FROM uri_facts").Scan(&value); err != nil {
			return err
		}
		if value != "retained" {
			t.Fatalf("reopen selected another file: %q", value)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
