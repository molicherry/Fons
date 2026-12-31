//go:build fons_data

package postgres

import "testing"

func TestCommitPressure(t *testing.T) {
	var s, peer Store
	const hz = 1_000_000_000
	if s.SlowCommits() {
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
	if s.SlowCommits() {
		t.Fatal("one outlier")
	}
	s.observeCommit(11, 10_001)
	if !s.SlowCommits() || peer.SlowCommits() {
		t.Fatal("history must be local to the store")
	}
	s.observeCommit(10, 10_001)
	if s.SlowCommits() {
		t.Fatal("old observation did not age out")
	}
	for range 8 {
		s.observeCommit(1_000_000, hz)
	}
	if !s.SlowCommits() {
		t.Fatal("sustained slow commits")
	}
	for range 8 {
		s.observeCommit(999_999, hz)
	}
	if s.SlowCommits() || s.commitHistory.Load() != 0 {
		t.Fatal("fast storage did not recover")
	}
}
