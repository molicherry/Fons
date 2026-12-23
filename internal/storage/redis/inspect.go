//go:build fons_data

package redis

import (
	"context"
	"fons.dev/fons/internal/fault"
	"time"
)

// InspectWriter is a read-only recovery probe for the local maintainer.
// It reveals no records and never changes the writer, even after a lost
// handover acknowledgement. Possession of a token alone grants no access.
func InspectWriter(ctx context.Context, address, id string) (string, error) {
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
	result, e := c.Eval(ctx, factGuard+`
if redis.call('EXISTS',k)==0 and redis.call('DBSIZE')==0 then return 'empty' end
if redis.call('HGET',k,'storage')~=ARGV[2] then return 'mismatch' end
return redis.call('HGET',k,'writer') or 'damaged'
`, []string{factKey}, run, id).Text()
	if e != nil {
		return "", unavailable(e)
	}
	if result == "empty" {
		return "", nil
	}
	if !identity.MatchString(result) {
		return "", fault.New("NOT_READY", "facts.inspect")
	}
	return result, nil
}
