//go:build fons_data

package redis

import (
	"context"
	"time"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
)

func inspect(ctx context.Context, address, id, script string, args ...any) (string, error) {
	if !identity.MatchString(id) {
		return "", fault.New("INVALID_ARGUMENT", "facts.identity")
	}
	c, e := client(address, time.Second)
	if e != nil {
		return "", e
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	run, e := healthy(ctx, c)
	if e != nil {
		return "", e
	}
	result, e := c.EvalRO(ctx, factGuard+script, []string{factKey}, append([]any{run, id}, args...)...).Text()
	if e != nil {
		return "", unavailable(e)
	}
	return result, nil
}

// InspectWriter reveals no records and never changes the writer, even after
// a lost handover acknowledgement. Possession of a token grants no access.
func InspectWriter(ctx context.Context, address, id string) (string, error) {
	result, e := inspect(ctx, address, id, `
if redis.call('EXISTS',k)==0 and redis.call('DBSIZE')==0 then return 'empty' end
if redis.call('HGET',k,'storage')~=ARGV[2] then return 'mismatch' end
return redis.call('HGET',k,'writer') or 'damaged'
`)
	if e != nil {
		return "", e
	}
	if result == "empty" {
		return "", nil
	}
	if !identity.MatchString(result) {
		return "", fault.New("NOT_READY", "facts.inspect")
	}
	return result, nil
}

// InspectReceipt verifies the original writer in the same read as the
// receipt. It neither opens a new writer nor clears any pending operation.
func InspectReceipt(ctx context.Context, address string, own storage.Ownership, id, previous, op string) (Fact, error) {
	if !identity.MatchString(previous) || !name.MatchString(op) {
		return Fact{}, fault.New("INVALID_ARGUMENT", "facts.review")
	}
	owner, err := ownerValue(own)
	if err != nil {
		return Fact{}, err
	}
	result, e := inspect(ctx, address, id, `
local storageID,owner,previous,op=unpack(ARGV,2)
`+previousOwner+`
local field='r:'..op
local expires=redis.call('HPTTL',k,'FIELDS',1,field)
if expires[1]>=0 then return 'ttl' end
local receipt=redis.call('HGET',k,field)
if not receipt then return 'missing' end
return 'value:'..receipt
`, owner, previous, op)
	if e != nil {
		return Fact{}, e
	}
	switch result {
	case "missing":
		return Fact{}, fault.New("NOT_FOUND", "facts.receipt")
	case "stale":
		return Fact{}, fault.New("OWNERSHIP_LOST", "facts.writer")
	}
	return readFact(result, "", true)
}
