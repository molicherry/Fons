//go:build fons_data

package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	driver "github.com/redis/go-redis/v9"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
)

const (
	// The display path can fall back to SQL without using its remaining
	// request deadline. Opening and conditional refills have their own bound.
	cacheLookupTimeout = 75 * time.Millisecond
	cacheTimeout       = 200 * time.Millisecond
	cacheTTL           = 30_000
	deleteTTL          = 86_460_000
)

type Entry struct {
	Source     string          `json:"source_id"`
	Generation string          `json:"source_generation"`
	Key        string          `json:"resource_key"`
	Revision   int64           `json:"revision,string"`
	Deleted    bool            `json:"deleted"`
	Payload    json.RawMessage `json:"payload"`
}
type Cache struct {
	c                       *driver.Client
	source, generation, key string
}

func OpenCache(ctx context.Context, address, source, generation string) (*Cache, error) {
	if !name.MatchString(source) || !identity.MatchString(generation) {
		return nil, fault.New("INVALID_ARGUMENT", "cache.source")
	}
	opts, err := clientOptions(address, cacheTimeout)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, cacheTimeout)
	defer cancel()
	// Every new pool connection, including a redial after an outage,
	// must be checked before it can read or change any projection.
	opts.OnConnect = checkCache
	c := driver.NewClient(opts)
	// Force the initial check with a command the cache already uses.
	present, err := c.Exists(ctx, factKey).Result()
	if err != nil || present != 0 {
		if err == nil {
			err = fault.New("NOT_READY", "cache.fact-dataset")
		}
		_ = c.Close()
		var public *fault.Error
		if errors.As(err, &public) {
			return nil, public
		}
		return nil, unavailable(err)
	}
	return &Cache{c: c, source: source, generation: generation, key: "fons:cache:v1:" + source + ":" + generation}, nil
}

func checkCache(ctx context.Context, c *driver.Conn) error {
	// Check the same physical connection in one read-only pipeline.
	// No projection command may run until all five replies are valid.
	p := c.Pipeline()
	details := serverInfo(ctx, p)
	policy := p.ConfigGet(ctx, "maxmemory-policy")
	aof := p.ConfigGet(ctx, "appendonly")
	limit := p.ConfigGet(ctx, "maxmemory")
	facts := p.Exists(ctx, factKey)
	_, execErr := p.Exec(ctx)
	if _, err := validatedInfo(details); err != nil {
		return unavailable(err)
	}
	if policy.Err() != nil || policy.Val()["maxmemory-policy"] != "allkeys-lru" {
		return fault.New("NOT_READY", "redis.maxmemory-policy")
	}
	if aof.Err() != nil || aof.Val()["appendonly"] != "no" {
		return fault.New("NOT_READY", "redis.appendonly")
	}
	mem, e := limit.Result()
	if e != nil || mem["maxmemory"] == "" || mem["maxmemory"] == "0" {
		return fault.New("NOT_READY", "cache.memory")
	}
	absent, err := facts.Result()
	if err != nil || absent != 0 {
		return fault.New("NOT_READY", "cache.fact-dataset")
	}
	if execErr != nil {
		return unavailable(execErr)
	}
	return nil
}
func (c *Cache) Close() error { return c.c.Close() }

func (c *Cache) encode(v Entry) (string, error) {
	if v.Source != c.source || v.Generation != c.generation {
		return "", fault.New("STALE_PLAN", "cache.generation")
	}
	if !name.MatchString(v.Key) || v.Revision <= 0 || len(v.Payload) > 65536 || v.Deleted && string(v.Payload) != "null" || !v.Deleted && !strings.HasPrefix(strings.TrimSpace(string(v.Payload)), "{") {
		return "", fault.New("INVALID_ARGUMENT", "cache.entry")
	}
	body, e := json.Marshal(v)
	if e != nil {
		return "", e
	}
	canonical, e := jsonwire.Canonical(body)
	if e != nil {
		return "", e
	}
	// Fixed-width decimal values avoid Lua double precision loss above 2^53.
	return fmt.Sprintf("%019d|%s", v.Revision, canonical), nil
}

const readCache = `
local v=redis.call('HGET',KEYS[1],ARGV[1])
if not v or string.sub(v,1,1)=='!' then return false end
local ttl=redis.call('HPTTL',KEYS[1],'FIELDS',1,ARGV[1])[1]
if ttl<=0 then return false end
return {v,ttl}
`

func (c *Cache) Get(ctx context.Context, key string) (Entry, bool, error) {
	if !name.MatchString(key) {
		return Entry{}, false, fault.New("INVALID_ARGUMENT", "cache.key")
	}
	ctx, cancel := context.WithTimeout(ctx, cacheLookupTimeout)
	defer cancel()
	values, err := c.c.Eval(ctx, readCache, []string{c.key}, key).Slice()
	if errors.Is(err, driver.Nil) {
		return Entry{}, false, nil
	}
	if err != nil || len(values) != 2 {
		return Entry{}, false, unavailable(err)
	}
	body, ok := values[0].(string)
	ttl, valid := values[1].(int64)
	var entry Entry
	if !ok || !valid || len(body) < 21 || json.Unmarshal([]byte(body[20:]), &entry) != nil || entry.Key != key {
		return Entry{}, false, fault.New("CONFLICT", "cache.value")
	}
	expected, e := c.encode(entry)
	if e != nil || body != expected {
		return Entry{}, false, fault.New("CONFLICT", "cache.value")
	}
	if entry.Deleted && ttl <= deleteTTL-cacheTTL {
		return Entry{}, false, nil
	}
	return entry, true, nil
}

// Missing fields require an authoritative reread. A fresh reservation
// supersedes any in-flight stale load. Eviction also revokes its token.
const updateCache = `
local k=KEYS[1]
local f,v,ttl,token,expected=unpack(ARGV)
local old=redis.call('HGET',k,f)
if expected~='' then
 if not old or old~=expected then return 'superseded' end
elseif not old or string.sub(old,1,1)=='!' then
 if token=='' then
  if old then redis.call('HDEL',k,f) end
  return 'ignored'
 end
 if not old and redis.call('HLEN',k)>=4096 then return 'full' end
 redis.call('HSET',k,f,token)
 redis.call('HPEXPIRE',k,2000,'FIELDS',1,f)
 return 'load'
else
 local a,b=string.sub(old,1,19),string.sub(v,1,19)
 if a>b or old==v then return 'ignored' end
 if a==b then return 'conflict' end
end
redis.call('HSET',k,f,v)
redis.call('HPEXPIRE',k,ttl,'FIELDS',1,f)
return 'applied'
`

type Load func(context.Context, string) (Entry, error)

// UpdatePresent keeps a hot projection current without starting a load. A
// pending load may have read before this commit. Revoke it atomically even
// when no replacement value is available: a receipt cannot seed a miss.
func (c *Cache) UpdatePresent(ctx context.Context, candidate Entry) error {
	return c.refresh(ctx, candidate, nil, "")
}

func (c *Cache) Refresh(ctx context.Context, candidate Entry, load Load) error {
	return c.refresh(ctx, candidate, load, "!"+core.Identity())
}

func (c *Cache) refresh(ctx context.Context, candidate Entry, load Load, token string) error {
	ctx, cancel := context.WithTimeout(ctx, cacheTimeout)
	defer cancel()
	key := candidate.Key
	expected := ""
	for range 2 {
		body, err := c.encode(candidate)
		if err != nil {
			return err
		}
		ttl := cacheTTL
		if candidate.Deleted {
			ttl = deleteTTL
		}
		result, e := c.c.Eval(ctx, updateCache, []string{c.key}, key, body, ttl, token, expected).Text()
		if e != nil {
			return unavailable(e)
		}
		switch result {
		case "applied", "superseded", "ignored":
			return nil
		case "conflict":
			return fault.New("CONFLICT", "cache.same-revision")
		case "full":
			return fault.New("RESOURCE_EXHAUSTED", "cache.capacity")
		case "load":
			if load == nil {
				return fault.New("NOT_READY", "cache.source-required")
			}
			candidate, e = load(ctx, key)
			if e != nil {
				return e
			}
			if candidate.Key != key {
				return fault.New("CONFLICT", "cache.source-key")
			}
			expected = token
		default:
			return fault.New("INTERNAL", "cache.protocol")
		}
	}
	return fault.New("NOT_READY", "cache.rebuild")
}
