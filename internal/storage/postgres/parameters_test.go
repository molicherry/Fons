//go:build fons_data

package postgres

import (
	"errors"
	"testing"

	"fons.dev/fons/internal/storage"
)

func TestRepositoryParameters(t *testing.T) {
	for _, tc := range []struct {
		sql, want string
		write     bool
	}{
		{"  select 1\n", "select 1", false},
		{"\u3000SeLeCt\u00a0?, '?', ? \t", "SeLeCt\u00a0$1, '?', $2", false},
		{`SELECT "a""?b", 'don''t ?;/* $ --', ?, ?`, `SELECT "a""?b", 'don''t ?;/* $ --', $1, $2`, false},
		{"SELECT ?,?,?,?,?,?,?,?,?,?,?", "SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11", false},
		{"WITH v AS (SELECT ?) SELECT * FROM v", "WITH v AS (SELECT $1) SELECT * FROM v", true},
		{"update t SET a=? WHERE b=?", "update t SET a=$1 WHERE b=$2", true},
		{"DELETE FROM t WHERE k=?", "DELETE FROM t WHERE k=$1", true},
		{"INSERT INTO t VALUES(?)", "INSERT INTO t VALUES($1)", true},
	} {
		for _, read := range []bool{false, true} {
			tx := &transaction{read: read}
			got, err := tx.bind(tc.sql)
			if read && tc.write {
				if got != "" || !errors.Is(err, storage.ErrReadOnly) {
					t.Errorf("write on reader: %q %v", got, err)
				}
			} else if got != tc.want || err != nil {
				t.Errorf("bind(%q): %q %v", tc.sql, got, err)
			}
			tx.closed.Store(true)
			if _, err := tx.bind(tc.sql); !errors.Is(err, storage.ErrTransactionClosed) {
				t.Fatal("closed scope", err)
			}
		}
	}
	for _, q := range []string{"", "\t\n", "SELECT?", "SHOW data", "SELECT $1", "SELECT 1;", "SELECT '?", `SELECT ?"`, `SELECT ?\x`, "SELECT ?--", "SELECT 1 /* ?", "SELECT ?; DELETE FROM t"} {
		if got, err := new(transaction).bind(q); err == nil || got != "" {
			t.Errorf("accepted %q as %q", q, got)
		}
	}
}

func BenchmarkRepositoryParameters(b *testing.B) {
	for _, tc := range []struct{ name, q string }{
		{"probe", "SELECT command_id,window_epoch,retry_window_ms,retired_before FROM fons_idempotency_windows WHERE app_id=? AND command_id=?"},
		{"receipt", "INSERT INTO fons_command_receipts(app_id,command_id,idempotency_scope,operation_id,issued_at,window_epoch,contract_version,request_digest,target_scope_json,outcome,result_contract,result_json,error_code,host_epoch,source_generation,committed_at,retain_until) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)"},
		{"literal", "SELECT events FROM event_capacity WHERE slot=1"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			tx := new(transaction)
			b.ReportAllocs()
			for b.Loop() {
				if _, err := tx.bind(tc.q); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
