//go:build fons_data

// Package pgtest allocates disposable databases under an explicitly supplied
// test cluster. Tests never initialize or drop the supplied database itself.
package pgtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"github.com/jackc/pgx/v5"
	"net/url"
	"os"
	"testing"
	"time"
)

func Postgres(t testing.TB) string { return create(t, false) }
func NonUTF8(t testing.TB) string  { return create(t, true) }
func create(t testing.TB, legacy bool) string {
	t.Helper()
	admin := os.Getenv("FONS_TEST_PG")
	if admin == "" {
		if os.Getenv("FONS_F2_ACCEPT") == "1" {
			t.Fatal("missing FONS_TEST_PG")
		}
		t.Skip("set FONS_TEST_PG to a disposable PostgreSQL cluster URL")
	}
	u, err := url.Parse(admin)
	if err != nil || u.Scheme != "postgres" && u.Scheme != "postgresql" || u.Query().Has("dbname") {
		t.Fatal("invalid test cluster URL")
	}
	var b [12]byte
	rand.Read(b[:])
	name := "fons_test_" + hex.EncodeToString(b[:])
	c, err := pgx.Connect(t.Context(), admin)
	if err != nil {
		t.Fatal(err)
	}
	stmt := "CREATE DATABASE " + name
	if legacy {
		stmt += " TEMPLATE template0 ENCODING 'SQL_ASCII' LC_CTYPE 'C' LC_COLLATE 'C'"
	}
	if _, err = c.Exec(t.Context(), stmt); err != nil {
		c.Close(context.Background())
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		defer c.Close(ctx)
		if _, err := c.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	u.Path = "/" + name
	return u.String()
}
