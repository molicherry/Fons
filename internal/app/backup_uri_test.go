package app

import (
	"context"
	"net/url"
	"path/filepath"
	"testing"
)

func TestSnapshotDSNWindowsDriveAndEscaping(t *testing.T) {
	for _, readonly := range []bool{false, true} {
		dsn := snapshotDSN(filepath.FromSlash("C:/with space/app#?%.sqlite"), readonly)
		u, err := url.Parse(dsn)
		if err != nil || u.Host != "" || u.Path != "/C:/with space/app#?%.sqlite" || u.Fragment != "" {
			t.Fatalf("snapshot path became URI authority or options: %q %+v err=%v", dsn, u, err)
		}
		want := "rw"
		if readonly {
			want = "ro"
		}
		if u.Query().Get("mode") != want || u.Query().Get("_pragma") == "" {
			t.Fatalf("snapshot options corrupted by path: %q", dsn)
		}
	}
}

func TestSnapshotDSNOpensExactSpecialCharacterPath(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	config := filepath.Join(dir, "fons.json")
	path := filepath.Join(dir, "source with space#%.sqlite")
	if err := Initialize(ctx, config, Config{Version: BootstrapVersion, AppID: "snapshot-uri", Database: "sqlite", Location: path}); err != nil {
		t.Fatal(err)
	}
	for _, readonly := range []bool{true, false} {
		db, conn, err := openSnapshot(ctx, path, readonly)
		if err != nil {
			t.Fatal(err)
		}
		var appID string
		err = conn.QueryRowContext(ctx, "SELECT app_id FROM fons_meta").Scan(&appID)
		_ = conn.Close()
		_ = db.Close()
		if err != nil || appID != "snapshot-uri" {
			t.Fatalf("snapshot opened another file: readonly=%v app=%q err=%v", readonly, appID, err)
		}
	}
}
