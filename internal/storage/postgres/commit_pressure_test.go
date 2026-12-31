//go:build fons_data

package postgres

import "testing"

func TestCommitPressure(t *testing.T) {
	var s, peer Store
	const hz = 1_000_000_000
	if s.WriteGroupLimit() != 1 {
		t.Fatal("no observations")
	}
	s.observeCommit(1_000_000, hz)
	for _, bad := range [][2]int64{{0, hz}, {-1, hz}, {1000, 0}, {1, 1000}} {
		s.observeCommit(bad[0], bad[1])
	}
	if s.commitHistory.Load() != 1 {
		t.Fatal("bad clock sample displaced a valid observation")
	}
	for range 6 {
		s.observeCommit(999_999, hz)
	}
	if s.WriteGroupLimit() != 1 {
		t.Fatal("one outlier")
	}
	s.observeCommit(11, 10_001)
	if s.WriteGroupLimit() != 4 || peer.WriteGroupLimit() != 1 {
		t.Fatal("history must be local to the store")
	}
	s.observeCommit(10, 10_001)
	if s.WriteGroupLimit() != 1 {
		t.Fatal("old observation did not age out")
	}
	for range 8 {
		s.observeCommit(1_000_000, hz)
	}
	if s.WriteGroupLimit() != 4 {
		t.Fatal("sustained slow commits")
	}
	for range 8 {
		s.observeCommit(999_999, hz)
	}
	if s.WriteGroupLimit() != 1 || s.commitHistory.Load() != 0 {
		t.Fatal("fast storage did not recover")
	}

	// Distinguish a single moderate sample from an immediate stall and
	// expire only the extra bit on the next valid record COMMIT.
	for _, freq := range []int64{hz, 10_001, 1_001} {
		var db Store
		stall := (freq-1)/10 + 1
		db.observeCommit(stall-1, freq)
		if db.WriteGroupLimit() != 1 {
			t.Fatal("below 100 ms", freq)
		}
		db.observeCommit(stall, freq)
		if db.WriteGroupLimit() != 6 || peer.WriteGroupLimit() != 1 {
			t.Fatal("at least 100 ms", freq)
		}
		db.observeCommit(1, 0)
		if db.WriteGroupLimit() != 6 {
			t.Fatal("invalid clock displaced a stall")
		}
		db.observeCommit(1, freq)
		if db.WriteGroupLimit() != 4 || db.commitHistory.Load() != 6 {
			t.Fatal("moderate pressure should remain", freq)
		}
		var isolated Store
		isolated.observeCommit(stall, freq)
		if isolated.WriteGroupLimit() != 6 {
			t.Fatal("first stall was ignored")
		}
		isolated.observeCommit(1, freq)
		if isolated.WriteGroupLimit() != 1 {
			t.Fatal("stale stall after recovery")
		}
	}
}
