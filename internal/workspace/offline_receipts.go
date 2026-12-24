//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/jsonwire"
	rec "fons.dev/fons/internal/recovery"
	"fons.dev/fons/internal/storage/postgres"
	"fons.dev/fons/internal/storage/sqlite"
)

var receiptDigest = regexp.MustCompile("^[0-9a-f]{64}$")

func validRecord(id, text string, revision int64) bool {
	return revision > 0 && len(id) > 0 && len(id) <= 255 && utf8.ValidString(id) && !strings.ContainsRune(id, 0) &&
		len(text) <= 1024 && utf8.ValidString(text)
}

// A prior operation may be replayed long after the next record revision.
// A valid latest row does not establish the scope of every retained result.
// Sort equal revisions together to check uniqueness with constant client
// memory, even if the workspace has a long command history.
func retainedReceipts(c context.Context, q *sql.Conn, x databaseState) error {
	if x.Receipts == 0 {
		return nil
	}
	projectionSQL := sqlite.OfflineReceiptProjection
	if x.Ref.Driver == "postgres" {
		projectionSQL = postgres.OfflineReceiptProjection
	}
	rows, err := q.QueryContext(c, `SELECT r.operation_id,r.issued_at,r.retain_until,r.committed_at,r.request_digest,
		r.target_scope_json,r.result_json,r.result_contract,r.host_epoch,r.source_generation,
		b.record_id,b.revision,b.last_operation_id
		FROM (`+projectionSQL+`) r LEFT JOIN example_transform_records b ON b.app_id=r.app_id AND b.record_id=r.target_key
		ORDER BY r.target_key,r.result_version`, "record_id", "revision")
	if err != nil {
		return err
	}
	defer rows.Close()
	var prevID string
	var prevRev, count int64
	cmd := headless.NewCommand()
	for rows.Next() {
		var op, digest, target, raw, contract, epoch, generation, id, last string
		var issued, keep, committed, rev int64
		if e := rows.Scan(&op, &issued, &keep, &committed, &digest, &target, &raw, &contract, &epoch, &generation, &id, &rev, &last); e != nil {
			return rec.Invalid("receipt-target")
		}
		if !operationID.MatchString(op) || !receiptDigest.MatchString(digest) || !storageID.MatchString(epoch) || !storageID.MatchString(generation) ||
			contract != headless.CommandID+"@"+headless.ContractVersion || len(raw) > 8192 || len(target) > 2048 {
			return rec.Invalid("receipt-identity")
		}
		at, _ := strconv.ParseInt(op[33:46], 10, 64)
		if at != issued || issued < x.Cutoff || keep != issued+headless.RetryWindowMS || committed < issued || committed > keep {
			return rec.Invalid("receipt-lifetime")
		}
		normalized, e := cmd.ValidateTarget([]byte(target))
		var v projection
		if e != nil || string(normalized) != target || jsonwire.StrictDecode([]byte(raw), &v) != nil || v.ID != id || !validRecord(v.ID, v.Text, v.Revision) ||
			v.Revision > rev || (v.Revision == rev) != (last == op) || prevID == id && prevRev == v.Revision {
			return rec.Invalid("receipt-revision")
		}
		want, _ := json.Marshal(v)
		if string(want) != raw {
			return rec.Invalid("receipt-value")
		}
		prevID, prevRev = id, v.Revision
		count++
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if count != x.Receipts {
		return rec.Invalid("receipt-count")
	}
	return nil
}
