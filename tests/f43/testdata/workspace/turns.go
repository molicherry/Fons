// Only added to internal/workspace by tests/f43/turns.py.
package workspace

import (
	"encoding/json"
	"os"
	"sync"
	"time"
)

const (
	probeInvoke = iota + 1
	probeTurn
	probeDelivery
)

// All timestamps use the monotonic clock of this process. Do not record
// commands, identifiers, payloads, service addresses or credentials.
var turnProbe = struct {
	sync.Mutex
	origin time.Time
	spans  [][3]int64
	runs   bool
}{origin: time.Now(), spans: make([][3]int64, 0, 4608)}

func markProbe(kind int64) func() {
	start := time.Since(turnProbe.origin).Nanoseconds()
	return func() {
		end := time.Since(turnProbe.origin).Nanoseconds()
		turnProbe.Lock()
		turnProbe.spans = append(turnProbe.spans, [3]int64{kind, start, end})
		turnProbe.runs = turnProbe.runs || kind == probeInvoke
		turnProbe.Unlock()
	}
}

// The fixture also starts a short-lived setup Host. Only the Host that
// handled the workload can save a trace, once, after worker shutdown.
func writeTurnProbe() {
	turnProbe.Lock()
	defer turnProbe.Unlock()
	if !turnProbe.runs {
		return
	}
	f, err := os.OpenFile(os.Getenv("FONS_TURN_TRACE"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		panic("cannot open event probe")
	}
	err = json.NewEncoder(f).Encode(turnProbe.spans)
	if f.Close() != nil || err != nil {
		panic("cannot save event probe")
	}
}
