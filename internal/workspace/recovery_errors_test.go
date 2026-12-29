//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
)

func TestRecoveryStorageErrors(t *testing.T) {
	check := func(cause error, code, reason, retry string) {
		t.Helper()
		problem := fault.Public(recoveryError(cause))
		if problem.Code != code || problem.Reason != reason || problem.Retry != retry || strings.Contains(string(encoded(problem)), "private") {
			t.Fatal("wrong public recovery error", problem)
		}
	}
	for _, kind := range mediaErrors {
		for _, cause := range kind.causes {
			native := &os.PathError{Op: "sync", Path: "private", Err: cause}
			check(native, kind.code, kind.reason, "after-change")
			check(errors.Join(native, storage.ErrCommitUnknown), "COMMIT_UNKNOWN", "workspace.commit", "reconcile")
			check(errors.Join(native, storage.ErrOwnershipLost), "OWNERSHIP_LOST", "workspace.owner", "reconcile")
		}
	}
	check(errors.Join(os.ErrExist, storage.ErrCommitUnknown), "COMMIT_UNKNOWN", "workspace.commit", "reconcile")
	check(errors.Join(storage.ErrOfflineSession, errors.New("private")), "NOT_READY", "recovery.sql-session", "after-change")
	check(errors.Join(storage.ErrOfflineSession, storage.ErrCommitUnknown), "COMMIT_UNKNOWN", "workspace.commit", "reconcile")
	check(errors.Join(storage.ErrOfflineSession, context.Canceled), "INVALID_ARGUMENT", "request.canceled", "never")
	check(errors.Join(storage.ErrOfflineSession, context.DeadlineExceeded), "DEADLINE_EXCEEDED", "request.deadline", "never")
	check(io.ErrUnexpectedEOF, "INTERNAL", "request.internal", "never")
	check(errors.New("private"), "INTERNAL", "request.internal", "never")
}
