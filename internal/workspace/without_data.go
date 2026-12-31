//go:build fons_web && !fons_data

package workspace

import (
	"context"
	"encoding/json"
	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
)

const hasData = false

type dataServices struct{}

func pgMigrations() []storage.Migration { return nil }
func openPG(context.Context, Config, bool) (storage.Database, error) {
	return nil, disabled()
}
func (h *Host) businessMigrations(bool, bool) []storage.Migration { return headless.Migrations() }
func (h *Host) dataMigrations() []storage.Migration               { return nil }
func (h *Host) startData(context.Context) error                   { return nil }
func (h *Host) closeData()                                        {}
func (h *Host) workers(context.Context) <-chan struct{} {
	done := make(chan struct{})
	close(done)
	return done
}
func (h *Host) dataCall(context.Context, string, json.RawMessage) (any, error) {
	return nil, disabled()
}
func (h *Host) active(c context.Context, f func(context.Context, *core.Domain, int64) error) error {
	return h.gate.Shared(c, func(ctx context.Context) error { return f(ctx, h.primary, 1) })
}
func (h *Host) domainByIdentity(c context.Context, id string) (*core.Domain, error) {
	if h.primary.Ownership().StorageIdentity != id {
		return nil, unavailable("identity")
	}
	return h.primary, nil
}
func (h *Host) recordContext(c context.Context, _ *core.Domain, _ string) context.Context {
	return sqlite.RecordCommand(c)
}
func (h *Host) recordWriter(d *core.Domain, target func() string) *core.Domain        { return d }
func (h *Host) recordControl(_ *core.Domain, repo businessControl) control.Repository { return repo }
func (h *Host) cacheCommit(context.Context, *core.Domain, json.RawMessage)            {}
