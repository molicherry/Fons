//go:build fons_data

package workspace

import (
	"context"
	"encoding/json"
	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/storage/redis"
	"os"
	"time"
)

// Called only under the active binding lease. A generation change waits for
// all users of the old cache. No cache connection exists before first use.
func (h *Host) cache(c context.Context, d *core.Domain) *redis.Cache {
	if !h.config.Cache {
		return nil
	}
	r := &h.data.redis
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.generation != d.Generation() {
		if r.cache != nil {
			_ = r.cache.Close()
		}
		r.cache = nil
		r.generation = d.Generation()
		r.retry = time.Time{}
	}
	if r.cache == nil && time.Now().After(r.retry) {
		r.cache, _ = redis.OpenCache(c, os.Getenv("FONS_CACHE"), d.ID(), d.Generation())
		if r.cache == nil {
			r.retry = time.Now().Add(time.Second)
		}
	}
	return r.cache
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
	c, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	cache := h.cache(c, d)
	if cache == nil {
		return
	}
	var current projection
	if decode(raw, &current) != nil || current.Revision == 0 {
		return
	}
	entry := redis.Entry{Source: d.ID(), Generation: d.Generation(), Key: recordKey(current.ID), Revision: current.Revision, Payload: raw}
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
		if cache := h.cache(c, d); cache != nil {
			v, found, e := cache.Get(c, key)
			if e == nil && found && !v.Deleted {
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
		h.cacheCommit(c, d, data)
		out = map[string]any{"data": data, "cached": false, "max_age_ms": "0"}
		return nil
	})
	return
}
