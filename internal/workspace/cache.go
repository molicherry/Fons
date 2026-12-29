//go:build fons_data

package workspace

import (
	"context"
	"encoding/json"
	"os"
	"time"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage/redis"
)

const cacheWriteBudget = 25 * time.Millisecond

// ConfigureCommandOutput reserves stderr for this standalone program's
// structured diagnostics. Embedded callers own their own driver logging.
func ConfigureCommandOutput() { redis.SilenceCommandLogs() }

// Called only under the active binding lease. A generation change waits for
// all users of the old cache. No cache connection exists before first use.
func (h *Host) cache(c context.Context, d *core.Domain, display bool) *redis.Cache {
	if !h.config.Cache || c.Err() != nil {
		return nil
	}
	r := &h.data.redis
	r.mu.Lock()
	if r.generation != d.Generation() {
		if r.cache != nil {
			_ = r.cache.Close()
		}
		r.cache = nil
		r.generation = d.Generation()
		r.prefetched.Store(false)
		r.retry = time.Time{}
	}
	// A failed lookup delays only further display probes. Writes still
	// invalidate reservations and update hot entries on an open client.
	if r.opening || (display || r.cache == nil) && time.Now().Before(r.retry) {
		r.mu.Unlock()
		return nil
	}
	if r.cache != nil {
		cache := r.cache
		r.mu.Unlock()
		return cache
	}
	// One caller opens the optional service. Other commands can complete
	// without waiting on the Redis configuration checks.
	r.opening = true
	r.mu.Unlock()
	cache, _ := redis.OpenCache(c, os.Getenv("FONS_CACHE"), d.ID(), d.Generation())
	r.mu.Lock()
	r.opening = false
	r.cache = cache
	if cache == nil && (!display || c.Err() == nil) {
		r.retry = time.Now().Add(time.Second)
	}
	r.mu.Unlock()
	return cache
}

// Only a failed optional service probe should delay later displays.
// Multiple in-flight failures must not keep moving the retry deadline.
func (r *redisServices) delayDisplay(ctx context.Context, cache *redis.Cache, err error) {
	if ctx.Err() != nil {
		return
	}
	switch fault.Public(err).Code {
	case "DEPENDENCY_BLOCKED", "DEADLINE_EXCEEDED":
		r.mu.Lock()
		defer r.mu.Unlock()
		if now := time.Now(); r.cache == cache && !now.Before(r.retry) {
			r.retry = now.Add(time.Second)
		}
	}
}

type projection struct {
	ID       string `json:"record_id"`
	Text     string `json:"text"`
	Revision int64  `json:"revision,string"`
}

func (h *Host) cacheCommit(ctx context.Context, d *core.Domain, raw json.RawMessage) {
	if !h.config.Cache {
		return
	}
	c, cancel := context.WithTimeout(ctx, cacheWriteBudget)
	defer cancel()
	if cache := h.cache(c, d, false); cache != nil {
		// This call still holds its operation guard. Leave cold fields to
		// display reads while other commands are using the same SQL pool.
		// A stream with no display consumer gets at most one speculative
		// fill attempt. Hot entries still receive every conditional update.
		fill := !h.locks.contended() && !h.data.redis.prefetched.Swap(true)
		h.refreshProjection(c, d, cache, raw, fill)
	}
}

func (h *Host) refreshProjection(c context.Context, d *core.Domain, cache *redis.Cache, raw json.RawMessage, fill bool) {
	var current projection
	if decode(raw, &current) != nil || current.Revision == 0 {
		return
	}
	// This owner inserts at revision 1 and never recycles a key within a
	// generation. Neither a cached value nor a pending authoritative read
	// can yield a positive revision below 1. Keep all requested fills.
	if !fill && current.Revision == 1 {
		return
	}
	entry := redis.Entry{Source: d.ID(), Generation: d.Generation(), Key: recordKey(current.ID), Revision: current.Revision, Payload: raw}
	if !fill {
		_ = cache.UpdatePresent(c, entry)
		return
	}
	// Missing fields must reserve first and then reread. Replaying an old
	// operation's receipt can never reconstruct a missing projection by itself.
	_ = cache.Refresh(c, entry, func(load context.Context, key string) (redis.Entry, error) {
		target, _ := json.Marshal(map[string]string{"record_id": current.ID})
		result, e := h.readFrom(load, d, 1, actor{name: "deployment"}, target)
		if e != nil {
			return redis.Entry{}, e
		}
		var v projection
		if decode(result, &v) != nil || v.ID != current.ID || v.Revision < current.Revision {
			return redis.Entry{}, unavailable("cache.read")
		}
		fresh := entry
		fresh.Payload = result
		fresh.Revision = v.Revision
		return fresh, nil
	})
}

func (h *Host) display(ctx context.Context, raw json.RawMessage) (out any, err error) {
	target, e := headless.NewCommand().ValidateTarget(raw)
	if e != nil {
		return nil, e
	}
	var record struct {
		ID string `json:"record_id"`
	}
	if e = decode(target, &record); e != nil {
		return nil, e
	}
	err = h.active(ctx, func(c context.Context, d *core.Domain, rev int64) error {
		if e := headless.DeploymentPolicy(c, "query", target); e != nil {
			return e
		}
		key := recordKey(record.ID)
		cache := h.cache(c, d, true)
		if cache != nil {
			defer h.data.redis.prefetched.Store(false)
			v, found, e := cache.Get(c, key)
			if e != nil {
				h.data.redis.delayDisplay(c, cache, e)
				cache = nil // No second Redis wait on the fallback path.
			} else if found && !v.Deleted {
				var stored projection
				if decode(v.Payload, &stored) == nil && stored.ID == record.ID && stored.Revision == v.Revision {
					out = map[string]any{"data": v.Payload, "cached": true, "max_age_ms": "30000"}
					return nil
				}
			}
		}
		data, e := h.readFrom(c, d, rev, actor{name: "deployment"}, target)
		if e != nil {
			return e
		}
		if cache != nil {
			h.refreshProjection(c, d, cache, data, true)
		}
		out = map[string]any{"data": data, "cached": false, "max_age_ms": "0"}
		return nil
	})
	return
}
