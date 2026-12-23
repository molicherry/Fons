//go:build fons_web && (linux || windows)

package react

import (
	"context"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/plugin/artifact"
	"fons.dev/fons/internal/storage"
)

// Account for the complete durable registry, not just the currently active
// browser manifest. Never collect a release with an uncertain catalog entry.
func (m *Manager) windows(ctx context.Context) (map[string]int64, error) {
	out := make(map[string]int64, len(m.releases))
	err := m.primary.Read(ctx, func(c context.Context, tx storage.Tx) error {
		rows, e := tx.Query(c, `SELECT release,retained_until FROM plugin_releases WHERE app_id=? LIMIT 33`, m.primary.AppID())
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var pin string
			var until int64
			if e = rows.Scan(&pin, &until); e != nil {
				return e
			}
			if m.releases[pin] == nil || until <= 0 {
				return fault.New("NOT_READY", "web.inventory")
			}
			out[pin] = until
		}
		if e = rows.Err(); e != nil {
			return e
		}
		if len(out) != len(m.releases) {
			return fault.New("NOT_READY", "web.inventory")
		}
		return nil
	})
	return out, err
}

func (m *Manager) Collect(ctx context.Context) (result artifact.Collection, err error) {
	err = m.gate.Exclusive(ctx, func(c context.Context) error {
		pins, e := m.windows(c)
		if e != nil {
			return e
		}
		keep := map[string]bool{m.runtime.flat.Release(): true}
		for pin := range pins {
			keep[pin] = true
		}
		for _, s := range m.active {
			if !keep[s.Release] {
				return fault.New("NOT_READY", "web.inventory")
			}
		}
		result, e = artifact.CollectFlat(c, m.root, keep, m.now().Add(-Retention))
		return e
	})
	return
}
