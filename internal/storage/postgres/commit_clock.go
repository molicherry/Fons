//go:build fons_data && !windows

package postgres

import "time"

type commitTime = time.Time

func startCommit() commitTime { return time.Now() }

func (s *Store) sampleCommit(start commitTime) {
	s.observeCommit(time.Since(start).Nanoseconds(), int64(time.Second))
}
