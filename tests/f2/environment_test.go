//go:build fons_data && fons_web && (linux || windows)

package f2_test

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"fons.dev/fons/internal/testdb"
	"github.com/jackc/pgx/v5"
)

func TestNativeEnvironment(t *testing.T) {
	out := fixture(t, "REPORT")
	var budget struct {
		Platform struct {
			PG    string `json:"postgres"`
			Redis string `json:"redis"`
		} `json:"platform"`
	}
	read(t, "budget.json", &budget)
	c, e := pgx.Connect(t.Context(), testdb.Postgres(t))
	must(t, e)
	defer c.Close(context.Background())
	var version, versionNum string
	must(t, c.QueryRow(t.Context(), "SELECT current_setting('server_version'),current_setting('server_version_num')").Scan(&version, &versionNum))
	pg, e := strconv.Atoi(versionNum)
	must(t, e)
	if pg < 160000 {
		t.Fatal("PostgreSQL 16 or newer required")
	}
	sqlite, err := sql.Open("sqlite", ":memory:")
	must(t, err)
	defer sqlite.Close()
	var build, source string
	must(t, sqlite.QueryRowContext(t.Context(), "SELECT sqlite_version(),sqlite_source_id()").Scan(&build, &source))
	info := object{"postgres": version, "sqlite": build, "sqlite_source_id": source}
	if strings.Fields(version)[0] != budget.Platform.PG {
		t.Fatal("PostgreSQL version", version)
	}
	if runtime.GOOS == "linux" {
		redis, e := exec.Command(os.Getenv("FONS_TEST_REDIS_SERVER"), "--version").Output()
		must(t, e)
		if !strings.Contains(string(redis), "v="+budget.Platform.Redis+" ") {
			t.Fatal("Redis version", string(redis))
		}
		info["redis"] = strings.TrimSpace(string(redis))
	}
	save(t, filepath.Join(out, "services.json"), info)
}
