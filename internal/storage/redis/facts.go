//go:build fons_data

package redis

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	driver "github.com/redis/go-redis/v9"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/storage"
)

const factKey = "fons:facts:v1"

type Maintenance struct {
	StorageID      string `json:"storage_identity"`
	PreviousWriter string `json:"previous_writer"`
	WritersStopped bool   `json:"writers_stopped"`
	Reconciled     bool   `json:"reconciled"`
}
type Fact struct {
	Key      string          `json:"key"`
	Revision int64           `json:"revision,string"`
	Value    json.RawMessage `json:"value"`
}
type Facts struct {
	c                             *driver.Client
	run, writer, storageID, owner string
	mu                            sync.Mutex
	pending, digest               string
}

func (f *Facts) Close() error      { return f.c.Close() }
func (f *Facts) Writer() string    { return f.writer }
func (f *Facts) StorageID() string { return f.storageID }
func healthy(ctx context.Context, c *driver.Client) (string, error) {
	values, err := info(ctx, c)
	if err != nil {
		return "", unavailable(err)
	}
	if values["aof_enabled"] != "1" || values["aof_last_write_status"] != "ok" || values["loading"] != "0" {
		return "", fault.New("NOT_READY", "redis.aof")
	}
	if e := config(ctx, c, map[string]string{"appendonly": "yes", "appendfsync": "always", "no-appendfsync-on-rewrite": "no", "aof-load-truncated": "no", "maxmemory-policy": "noeviction"}); e != nil {
		return "", e
	}
	return values["run_id"], nil
}

const factGuard = `
local k=KEYS[1]
if string.match(redis.call('INFO','server'),'run_id:(%w+)')~=ARGV[1] then return 'stale' end
if redis.call('PTTL',k)>=0 then return 'ttl' end
if redis.call('EXISTS',k)==1 then
 local objects=tonumber(redis.call('HGET',k,'objects'))
 local receipts=tonumber(redis.call('HGET',k,'receipts'))
 if not objects or not receipts or redis.call('HLEN',k)~=5+2*objects+receipts then return 'damaged' end
end
`

const openFact = factGuard + `
local storageID,owner,previous,writer=ARGV[2],ARGV[3],ARGV[4],ARGV[5]
if redis.call('EXISTS',k)==0 then
 if previous~='' or redis.call('DBSIZE')~=0 then return 'missing' end
 redis.call('HSET',k,'storage',storageID,'owner',owner,'writer',writer,'objects',0,'receipts',0)
 return 'opened'
end
if previous=='' or redis.call('HGET',k,'storage')~=storageID or redis.call('HGET',k,'writer')~=previous then return 'stale' end
local old=redis.call('HGET',k,'owner')
if not old or string.sub(old,1,97)~=string.sub(owner,1,97) then return 'stale' end
local oldTerm,newTerm=string.sub(old,99,117),string.sub(owner,99,117)
if oldTerm>newTerm or (oldTerm==newTerm and old~=owner) then return 'stale' end
redis.call('HSET',k,'owner',owner,'writer',writer)
return 'opened'
`

// OpenFacts is a maintenance operation. An absent previous token is valid
// only for a new, empty standalone database. No watcher promotes a writer.
func OpenFacts(ctx context.Context, address string, own storage.Ownership, m Maintenance) (*Facts, error) {
	if !m.WritersStopped || !m.Reconciled || !identity.MatchString(m.StorageID) || m.PreviousWriter != "" && !identity.MatchString(m.PreviousWriter) ||
		own.AppID == "" || own.OwnerTerm <= 0 || !identity.MatchString(own.OwnerLineage) || !identity.MatchString(own.HostEpoch) {
		return nil, fault.New("NOT_READY", "facts.maintenance")
	}
	c, err := client(address, time.Second)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	ok := false
	defer func() {
		if !ok {
			c.Close()
		}
	}()
	run, err := healthy(ctx, c)
	if err != nil {
		return nil, err
	}
	app, err := jsonwire.Digest(own.AppID)
	if err != nil {
		return nil, err
	}
	term := strconv.FormatInt(own.OwnerTerm, 10)
	owner := app + "." + own.OwnerLineage + "." + strings.Repeat("0", 19-len(term)) + term + "." + own.HostEpoch
	f := &Facts{c: c, run: run, owner: owner, writer: core.Identity(), storageID: m.StorageID}
	result, e := c.Eval(ctx, openFact, []string{factKey}, run, m.StorageID, owner, m.PreviousWriter, f.writer).Text()
	if e != nil {
		return nil, fault.New("COMMIT_UNKNOWN", "facts.handover")
	}
	if result != "opened" {
		return nil, fault.New("NOT_READY", "facts."+result)
	}
	ok = true
	return f, nil
}

// No write precedes the final HSET. Redis Lua errors do not roll back
// previous commands, so the fact, version, quotas and receipt share one HSET.
const factOperation = factGuard + `
local storageID,owner,writer,mode,op,key,digest,before,after,body=unpack(ARGV,2)
if redis.call('HGET',k,'storage')~=storageID or redis.call('HGET',k,'owner')~=owner or redis.call('HGET',k,'writer')~=writer then return 'stale' end
local fields={'storage','owner','writer','objects','receipts','v:'..key,'o:'..key,'r:'..op}
local ttl=redis.call('HPTTL',k,'FIELDS',#fields,unpack(fields))
for _,n in ipairs(ttl) do if n>=0 then return 'ttl' end end
if mode=='get' then
 local data=redis.call('HGET',k,'o:'..key)
 if not data then return 'missing' end
 return 'value:'..data
end
local prior=redis.call('HGET',k,'r:'..op)
if prior then
 if digest~='' and string.sub(prior,1,64)~=digest then return 'conflict' end
 return 'value:'..string.sub(prior,65)
end
if mode=='receipt' then return 'missing' end
local revision=redis.call('HGET',k,'v:'..key) or '0'
if revision~=before then return 'conflict' end
local n=tonumber(redis.call('HGET',k,'objects'))
local r=tonumber(redis.call('HGET',k,'receipts'))
if revision=='0' then n=n+1 end
if n>4096 or r>=32768 then return 'full' end
redis.call('HSET',k,'objects',n,'receipts',r+1,'v:'..key,after,'o:'..key,body,'r:'..op,digest..body)
return 'value:'..body
`

func (f *Facts) Get(ctx context.Context, key string) (Fact, error) {
	return f.do(ctx, "get", "", key, 0, nil)
}
func (f *Facts) Receipt(ctx context.Context, operation string) (Fact, error) {
	return f.do(ctx, "receipt", operation, "", 0, nil)
}
func (f *Facts) Put(ctx context.Context, operation, key string, expected int64, value json.RawMessage) (Fact, error) {
	return f.do(ctx, "put", operation, key, expected, value)
}
func (f *Facts) do(ctx context.Context, mode, op, key string, before int64, value json.RawMessage) (Fact, error) {
	var zero Fact
	if mode != "get" && !name.MatchString(op) || mode != "receipt" && !name.MatchString(key) || before < 0 || before == math.MaxInt64 {
		return zero, fault.New("INVALID_ARGUMENT", "facts.request")
	}
	var body []byte
	var digest string
	if mode == "put" {
		if len(value) > 4096 || jsonwire.Validate(value) != nil || !strings.HasPrefix(strings.TrimSpace(string(value)), "{") {
			return zero, fault.New("INVALID_ARGUMENT", "facts.value")
		}
		next := Fact{Key: key, Revision: before + 1, Value: value}
		var e error
		digest, e = jsonwire.Digest(next)
		if e != nil {
			return zero, e
		}
		body, _ = json.Marshal(next)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pending != "" {
		if mode == "put" && (op != f.pending || digest != f.digest) {
			return zero, fault.New("COMMIT_UNKNOWN", "facts.pending")
		}
		if mode == "receipt" && op == f.pending {
			digest = f.digest
		}
	}
	run, e := healthy(ctx, f.c)
	// A dead pooled socket can hide a restart. Retry the read-only probe
	// once within the original deadline, never the mutation itself.
	if e != nil && fault.Public(e).Code == "DEPENDENCY_BLOCKED" && ctx.Err() == nil {
		run, e = healthy(ctx, f.c)
	}
	if e != nil {
		return zero, e
	}
	if run != f.run {
		return zero, fault.New("OWNERSHIP_LOST", "facts.restarted")
	}
	result, e := f.c.Eval(ctx, factOperation, []string{factKey}, run, f.storageID, f.owner, f.writer, mode, op, key, digest, before, before+1, string(body)).Text()
	if e != nil {
		var server driver.Error
		if errors.As(e, &server) && strings.HasPrefix(e.Error(), "OOM ") {
			return zero, fault.New("RESOURCE_EXHAUSTED", "facts.memory")
		}
		if mode == "put" {
			f.pending = op
			f.digest = digest
			return zero, fault.New("COMMIT_UNKNOWN", "facts.reply")
		}
		return zero, unavailable(e)
	}
	switch result {
	case "missing":
		if op != "" && f.pending == op {
			return zero, fault.New("COMMIT_UNKNOWN", "facts.pending")
		}
		return zero, fault.New("NOT_FOUND", "facts.missing")
	case "conflict":
		return zero, fault.New("CONFLICT", "facts.cas")
	case "full":
		return zero, fault.New("RESOURCE_EXHAUSTED", "facts.capacity")
	case "stale":
		return zero, fault.New("OWNERSHIP_LOST", "facts.writer")
	case "damaged":
		return zero, fault.New("NOT_READY", "facts.damaged")
	case "ttl":
		return zero, fault.New("NOT_READY", "facts.ttl")
	}
	var out Fact
	if !strings.HasPrefix(result, "value:") || jsonwire.StrictDecode([]byte(result[6:]), &out) != nil || !name.MatchString(out.Key) || out.Revision <= 0 || key != "" && out.Key != key {
		return zero, fault.New("NOT_READY", "facts.value")
	}
	if op != "" && op == f.pending {
		f.pending = ""
		f.digest = ""
	}
	return out, nil
}
