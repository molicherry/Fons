//go:build fons_data

package postgres

import (
	"math/bits"

	"fons.dev/fons/internal/storage"
)

// The low byte holds one bit per confirmed record COMMIT, newest first.
// A separate bit describes only the most recent sample. Keep the hint and
// the history together so a grant never reads two different generations.
const stalledCommit = 1 << 8

func (s *Store) WriteGroupLimit() int {
	history := s.commitHistory.Load()
	if history&stalledCommit != 0 {
		return storage.MaxWriteGroup
	}
	if bits.OnesCount8(uint8(history)) >= 2 {
		return storage.PressureWriteGroup
	}
	return 1
}

func (s *Store) observeCommit(ticks, frequency int64) {
	if ticks <= 0 || frequency <= 1000 {
		return
	}
	// Round both thresholds up to whole ticks, even on clocks whose
	// frequency is not a multiple of 1000.
	var sample uint32
	if ticks > (frequency-1)/1000 {
		sample = 1 // at least 1 ms
	}
	if ticks > (frequency-1)/10 {
		sample |= stalledCommit // at least 100 ms
	}
	for {
		prior := s.commitHistory.Load()
		next := (prior<<1)&0xff | sample
		if prior == next || s.commitHistory.CompareAndSwap(prior, next) {
			return
		}
	}
}
