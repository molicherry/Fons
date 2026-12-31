//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// OfflineSQL borrows one physical connection for the maintenance window.
// It is deliberately absent from every regular application build.
type OfflineSQL struct {
	DB       *sql.DB
	Conn     *sql.Conn
	Service  string
	Snapshot func(context.Context) ([]byte, error)
	// StableSnapshot orders the post-restore image for repeatable comparison.
	StableSnapshot func(context.Context) ([]byte, error)
	Check          func(context.Context) error
	Disconnected   func() bool
	// BackendPID identifies the PostgreSQL session for post-commit readback.
	BackendPID int32
	committed  bool
}

const MaxSnapshot = 128 << 20

var ErrSnapshotLimit = errors.New("snapshot exceeds the offline limit")
var ErrOfflineSession = errors.New("offline SQL session unavailable")

// End preserves errors from the original operation. Check the connection
// before closing it, without issuing another statement or retrying a commit.
func (s *OfflineSQL) End(failure *error) {
	if failure != nil && *failure != nil && s.Disconnected != nil && s.Disconnected() {
		*failure = errors.Join(*failure, ErrOfflineSession)
	}
	s.Close()
}

func (s *OfflineSQL) Close() {
	if s.Conn != nil {
		if !s.committed {
			c, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_, _ = s.Conn.ExecContext(c, "ROLLBACK")
			cancel()
		}
		_ = s.Conn.Close()
	}
	if s.DB != nil {
		_ = s.DB.Close()
	}
}

func (s *OfflineSQL) Commit(ctx context.Context) error {
	if err := s.Check(ctx); err != nil {
		return err
	}
	if _, err := s.Conn.ExecContext(ctx, "COMMIT"); err != nil {
		return errors.Join(ErrCommitUnknown, err)
	}
	s.committed = true
	return nil
}
