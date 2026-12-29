//go:build fons_data

// Package execution contains the bounded defaults shared by persistent modules.
package execution

import (
	"database/sql"
	"fons.dev/fons/internal/fault"
	"regexp"
	"time"
)

const (
	Attempts    = 5
	LeaseMS     = 30000
	RetentionMS = 86400000
	MaxPayload  = 65536
	Batch       = 64
)

type Clock func() time.Time

func (c Clock) Millis() int64 {
	if c == nil {
		return time.Now().UnixMilli()
	}
	return c().UnixMilli()
}
func BackoffMS(attempt int64) int64 { return min(60000, int64(1000)<<min(6, max(0, attempt-1))) }

var identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9./_:@-]{0,254}$`)

func Names(values ...string) bool {
	for _, s := range values {
		if !identifier.MatchString(s) {
			return false
		}
	}
	return true
}
func Changed(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fault.New("CONFLICT", "execution.cas")
	}
	return nil
}
