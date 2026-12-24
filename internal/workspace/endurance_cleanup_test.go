//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"fmt"
	"slices"
	"time"

	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/testdb"
)

func (s *trial) assertCounts(records, receipts, tasks int) {
	s.t.Helper()
	testdb.Count(s.t, s.active, "SELECT count(*) FROM example_transform_records", records)
	testdb.Count(s.t, s.active, "SELECT count(*) FROM fons_command_receipts", receipts)
	testdb.Count(s.t, s.active, "SELECT count(*) FROM outbox_events", receipts)
	testdb.Count(s.t, s.active, "SELECT count(*) FROM outbox_deliveries", receipts)
	testdb.Count(s.t, s.h.primary, "SELECT count(*) FROM inbox_receipts", receipts)
	testdb.Count(s.t, s.h.primary, "SELECT count(*) FROM tasks", tasks)
	testdb.Count(s.t, s.h.primary, "SELECT count(*) FROM task_attempts", tasks)
	testdb.Count(s.t, s.h.primary, "SELECT count(*) FROM plugin_releases", 2)
}

func (s *trial) cleanup(total int, ids []string) {
	t := s.t
	t.Helper()
	l := s.budget.Life
	// Retire only through this controlled watermark. Insert real protected
	// traffic just beyond it and verify those deduplication guarantees.
	cutoff := time.Now().UnixMilli() + 1
	clock := func() time.Time { return time.UnixMilli(cutoff + l.Retention) }
	for time.Now().UnixMilli() <= cutoff {
		time.Sleep(time.Millisecond)
	}
	keep := s.saveRecord()
	newTask := args{"idempotency_key": "protected"}
	protected := s.call("task.submit", newTask)
	s.drain(total+1, len(ids)+1)
	s.assertCounts(total+1, total+1, len(ids)+1)
	s.result["before_cleanup"] = args{"records": total + 1, "receipts": total + 1, "events": total + 1, "tasks": len(ids) + 1}
	start := time.Now()
	q := s.h.queue()
	q.Clock = clock
	if e := q.RetireLocal(t.Context(), []string{ids[0], protected["task_id"].(string)}); e == nil {
		t.Fatal("protected task retired")
	}
	for part := range slices.Chunk(ids, ex.Batch) {
		if e := q.RetireLocal(t.Context(), part); e != nil {
			t.Fatal(e)
		}
	}
	for floor := 1; floor <= total; {
		next := min(total+1, floor+ex.Batch)
		op := fmt.Sprint("cleanup.", floor)
		if e := s.h.retireEvents(t.Context(), s.active, s.active.Namespace(), op, int64(next), clock); e != nil {
			t.Fatal(op, e)
		}
		floor = next
	}
	if e := s.h.retireEvents(t.Context(), s.active, s.active.Namespace(), "protected", int64(total+2), clock); e == nil {
		t.Fatal("protected event retired")
	}
	for _, want := range []int64{int64(total), 0} {
		n, e := s.h.cleanupRecords(t.Context(), s.active.Ownership().StorageIdentity, clock)
		if e != nil || n != want {
			t.Fatal("cleanup count", n, want, e)
		}
	}
	elapsed := time.Since(start)
	if elapsed > time.Duration(l.Cleanup)*time.Second {
		t.Fatal("slow retirement", elapsed)
	}
	if s.call("task.submit", newTask)["task_id"] != protected["task_id"] {
		t.Fatal("lost task receipt")
	}
	if s.call("record.put", keep)["outcome"] != "succeeded" {
		t.Fatal("lost saved receipt")
	}
	s.call("record.result", args{"operation_id": keep["operation_id"]})
	s.assertCounts(total+1, 1, 1)
	s.result["after_cleanup"] = args{"records": total + 1, "receipts": 1, "events": 1, "tasks": 1, "elapsed_ms": elapsed.Milliseconds(), "retired_events": total, "retired_tasks": len(ids)}
	s.save()
}
func (s *trial) saveRecord() args { return s.operator.save("protected", "0", "current") }
