//go:build fons_data && fons_web && (linux || windows)

// Package f2_test drives independent native Host processes against disposable
// services. The caller supplies the admin URL and binaries, never production data.
package f2_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"fons.dev/fons/internal/testdb"
)

type object = map[string]any

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func fixture(t *testing.T, name string) string {
	t.Helper()
	value := os.Getenv("FONS_F2_" + name)
	if value == "" {
		if os.Getenv("FONS_F2_ACCEPT") == "1" {
			t.Fatal("missing FONS_F2_" + name)
		}
		t.Skip("run verify:f2 for the native F2 matrix")
	}
	return value
}
func read(t *testing.T, name string, v any) {
	t.Helper()
	raw, e := os.ReadFile(name)
	must(t, e)
	must(t, json.Unmarshal(raw, v))
}
func save(t *testing.T, name string, v any) {
	t.Helper()
	raw, e := json.MarshalIndent(v, "", "  ")
	must(t, e)
	must(t, os.WriteFile(name, append(raw, '\n'), 0600))
}

type services struct {
	primary, source string
	cache, facts    *testdb.Redis
}

func setup(t *testing.T, driver string, source, redis bool) services {
	t.Helper()
	var svc services
	if driver == "postgres" {
		svc.primary = testdb.Postgres(t)
	}
	if source {
		svc.source = testdb.Postgres(t)
	}
	if redis {
		svc.cache = testdb.StartRedis(t, "cache")
		svc.facts = testdb.StartRedis(t, "facts")
		t.Setenv("FONS_CACHE", svc.cache.URL)
		t.Setenv("FONS_FACTS", svc.facts.URL)
	}
	t.Setenv("FONS_PRIMARY", svc.primary)
	t.Setenv("FONS_SOURCE_RECORDS", svc.source)
	return svc
}
func TestNativeBrowser(t *testing.T) {
	binary := fixture(t, "WEB_BIN")
	browser := fixture(t, "BROWSER")
	out := fixture(t, "REPORT")
	var contract struct {
		Browser []string `json:"browser_cases"`
		Data    []string `json:"data_cases"`
	}
	read(t, "web-v1.json", &contract)
	for _, name := range []string{"web", "sqlite", "postgres"} {
		t.Run(name, func(t *testing.T) {
			data := name != "web"
			args := []string{"../../web/acceptance.mjs", "--browser", browser, "--out", filepath.Join(out, name)}
			executable := binary
			if data {
				redis := runtime.GOOS == "linux"
				setup(t, name, true, redis)
				args = append(args, "--data", "--primary", name)
				if redis {
					args = append(args, "--redis")
				}
				executable = fixture(t, "FULL_BIN")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			script := exec.CommandContext(ctx, "node", append(args, "--binary", executable)...)
			log, e := script.CombinedOutput()
			if e != nil {
				t.Fatalf("%s: %v\n%s", name, e, log)
			}
			var record struct {
				Passed   bool     `json:"passed"`
				Cases    []string `json:"cases"`
				Chromium string   `json:"chromium"`
			}
			read(t, filepath.Join(out, name, "browser.json"), &record)
			expected := slices.Clone(contract.Browser)
			if data {
				expected = append(expected, contract.Data...)
			}
			if !record.Passed || len(expected) == 0 || !slices.Equal(record.Cases, expected) {
				t.Fatalf("incomplete native browser run %s", log)
			}
			t.Log(record.Chromium, strings.Join(record.Cases, "\n"))
		})
	}
}
