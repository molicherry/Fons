//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package redis

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/storage"
	driver "github.com/redis/go-redis/v9"
)

// A fact image includes every version receipt as well as the latest object.
// It deliberately contains no server configuration, credentials or cache.
type FactImage struct {
	Owner             storage.Ownership
	Service, Run      string
	Objects, Receipts int
	Data              []byte
}

func damaged() error { return fault.New("NOT_READY", "facts.snapshot") }

// The owner can predate the last SQL restart. It cannot be from another
// branch, a future term or a different epoch of the same term.
func validateFacts(fields map[string]string, primary storage.Ownership, id string) (FactImage, error) {
	var f FactImage
	if !identity.MatchString(id) || fields["storage"] != id || !identity.MatchString(fields["writer"]) {
		return f, damaged()
	}
	parts := strings.Split(fields["owner"], ".")
	if len(parts) != 4 || parts[1] != primary.OwnerLineage {
		return f, damaged()
	}
	term, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || term > primary.OwnerTerm || term == primary.OwnerTerm && parts[3] != primary.HostEpoch {
		return f, damaged()
	}
	f.Owner = storage.Ownership{AppID: primary.AppID, StorageIdentity: id, OwnerLineage: parts[1], OwnerTerm: term, HostEpoch: parts[3]}
	want, err := ownerValue(f.Owner)
	if err != nil || fields["owner"] != want {
		return f, damaged()
	}
	type version struct {
		key      string
		revision int64
	}
	receipts := map[version]bool{}
	versions := map[string]int64{}
	for k, v := range fields {
		if !utf8.ValidString(k) || !utf8.ValidString(v) {
			return f, damaged()
		}
		switch k {
		case "storage", "owner", "writer", "objects", "receipts":
			continue
		}
		if len(k) < 3 || !name.MatchString(k[2:]) || len(v) > 26<<10 {
			return f, damaged()
		}
		key := k[2:]
		switch k[:2] {
		case "o:":
			item, e := readFact("value:"+v, key, false)
			if e != nil || item.Revision > 32768 || fields["v:"+key] != strconv.FormatInt(item.Revision, 10) {
				return f, damaged()
			}
			versions[key] = item.Revision
		case "v:":
			if fields["o:"+key] == "" {
				return f, damaged()
			}
		case "r:":
			item, e := readFact("value:"+v, "", true)
			if e != nil || item.Revision > 32768 {
				return f, damaged()
			}
			if canonical, e := jsonwire.Canonical(item.Value); e != nil || len(canonical) > 4096 {
				return f, damaged()
			}
			pair := version{item.Key, item.Revision}
			if receipts[pair] {
				return f, damaged()
			}
			receipts[pair] = true
			if fields["v:"+item.Key] == strconv.FormatInt(item.Revision, 10) && fields["o:"+item.Key] != v[64:] {
				return f, damaged()
			}
		default:
			return f, damaged()
		}
	}
	f.Objects = len(versions)
	f.Receipts = len(receipts)
	if f.Objects > 4096 || f.Receipts > 32768 || fields["objects"] != strconv.Itoa(f.Objects) || fields["receipts"] != strconv.Itoa(f.Receipts) {
		return f, damaged()
	}
	for pair := range receipts {
		if versions[pair.key] < pair.revision {
			return f, damaged()
		}
	}
	var total int64
	for _, v := range versions {
		total += v
	}
	if total != int64(f.Receipts) {
		return f, damaged()
	}
	return f, nil
}

func InspectFacts(data []byte, primary storage.Ownership, id string) (FactImage, error) {
	var fields map[string]string
	if len(data) > storage.MaxSnapshot || jsonwire.StrictDecode(data, &fields) != nil {
		return FactImage{}, damaged()
	}
	return validateFacts(fields, primary, id)
}

func isolated(ctx context.Context, tx *driver.Tx, run string, n int64) error {
	clients, err := tx.ClientList(ctx).Result()
	if err != nil {
		return unavailable(err)
	}
	if strings.Count(strings.TrimSpace(clients), "\n") != 0 || strings.TrimSpace(clients) == "" {
		return fault.New("CONFLICT", "facts.clients")
	}
	ok, err := tx.EvalRO(ctx, `if string.match(redis.call('INFO','server'),'run_id:(%w+)')==ARGV[1] and redis.call('DBSIZE')==tonumber(ARGV[2]) then return 1 end return 0`, nil, run, n).Int()
	if err != nil {
		return unavailable(err)
	}
	if ok != 1 {
		return fault.New("CONFLICT", "facts.isolation")
	}
	return nil
}

func CaptureFacts(ctx context.Context, address string, primary storage.Ownership, id string) (FactImage, error) {
	var zero FactImage
	c, e := client(address, 10*time.Second)
	if e != nil {
		return zero, e
	}
	defer c.Close()
	run, e := healthy(ctx, c)
	if e != nil {
		return zero, e
	}
	values, e := info(ctx, c)
	if e != nil || values["run_id"] != run {
		return zero, damaged()
	}
	var fields map[string]string
	e = c.Watch(ctx, func(tx *driver.Tx) error {
		if err := isolated(ctx, tx, run, 1); err != nil {
			return err
		}
		valid, err := tx.EvalRO(ctx, factGuard+`
        if redis.call("EXISTS",k)~=1 or redis.call("HLEN",k)>40965 then return 'invalid' end
        return 'valid'`, []string{factKey}, run).Text()
		if err != nil || valid != "valid" {
			return damaged()
		}
		size, err := tx.MemoryUsage(ctx, factKey, 0).Result()
		if err != nil || size > storage.MaxSnapshot {
			return storage.ErrSnapshotLimit
		}
		fields, err = tx.HGetAll(ctx, factKey).Result()
		if err != nil {
			return unavailable(err)
		}
		keys := slices.Collect(maps.Keys(fields))
		for batch := range slices.Chunk(keys, 512) {
			ttls, err := tx.HPTTL(ctx, factKey, batch...).Result()
			if err != nil || len(ttls) != len(batch) {
				return damaged()
			}
			for _, ttl := range ttls {
				if ttl != -1 {
					return damaged()
				}
			}
		}
		_, err = tx.TxPipelined(ctx, func(p driver.Pipeliner) error { p.Ping(ctx); return nil })
		if err != nil {
			return damaged()
		}
		return nil
	}, factKey)
	if e != nil {
		return zero, e
	}
	f, e := validateFacts(fields, primary, id)
	if e != nil {
		return zero, e
	}
	f.Run, f.Service = run, values["redis_version"]
	f.Data, e = json.Marshal(fields)
	if e != nil || len(f.Data) > storage.MaxSnapshot {
		return zero, storage.ErrSnapshotLimit
	}
	return f, nil
}

// Inspect a dedicated, empty fact server before any restore work. The run
// pin is checked again on the connection performing the single HSET.
func EmptyFacts(ctx context.Context, address, version string) (string, error) {
	c, e := client(address, 3*time.Second)
	if e != nil {
		return "", e
	}
	defer c.Close()
	run, e := healthy(ctx, c)
	if e != nil {
		return "", e
	}
	values, e := info(ctx, c)
	if e != nil || values["run_id"] != run || values["redis_version"] != version {
		return "", damaged()
	}
	e = c.Watch(ctx, func(tx *driver.Tx) error { return isolated(ctx, tx, run, 0) }, factKey)
	return run, e
}

func RestoreFacts(ctx context.Context, address, run, id string, old, next storage.Ownership, data []byte) ([32]byte, error) {
	var zero [32]byte
	var fields map[string]string
	if len(data) > storage.MaxSnapshot || jsonwire.StrictDecode(data, &fields) != nil {
		return zero, damaged()
	}
	if _, e := validateFacts(fields, old, id); e != nil {
		return zero, e
	}
	if next.AppID != old.AppID || next.OwnerLineage == old.OwnerLineage || next.HostEpoch == old.HostEpoch || next.OwnerTerm != 1 {
		return zero, damaged()
	}
	nextOwner, e := ownerValue(next)
	if e != nil {
		return zero, e
	}
	fields["owner"], fields["writer"] = nextOwner, core.Identity()
	c, e := client(address, 10*time.Second)
	if e != nil {
		return zero, e
	}
	current, e := healthy(ctx, c)
	if e != nil || current != run {
		_ = c.Close()
		return zero, damaged()
	}
	// WATCH protects non-replacement. Redis executes a single fact change,
	// so an OOM or disconnected client cannot leave a partially built hash.
	e = c.Watch(ctx, func(tx *driver.Tx) error {
		if err := isolated(ctx, tx, run, 0); err != nil {
			return err
		}
		var inserted *driver.IntCmd
		_, err := tx.TxPipelined(ctx, func(p driver.Pipeliner) error {
			inserted = p.HSet(ctx, factKey, fields)
			return nil
		})
		if errors.Is(err, driver.TxFailedErr) {
			return fault.New("CONFLICT", "facts.changed")
		}
		if err != nil || int(inserted.Val()) != len(fields) {
			return storage.ErrCommitUnknown
		}
		ack, err := tx.WaitAOF(ctx, 1, 0, 2*time.Second).Result()
		if err != nil || len(ack) != 2 || ack[0] != 1 {
			return storage.ErrCommitUnknown
		}
		return nil
	}, factKey)
	closeErr := c.Close()
	if e != nil {
		return zero, e
	}
	if closeErr != nil {
		return zero, storage.ErrCommitUnknown
	}
	want, e := json.Marshal(fields)
	if e != nil {
		return zero, e
	}
	got, e := CaptureFacts(ctx, address, next, id)
	if e != nil || got.Run != run || !bytes.Equal(got.Data, want) {
		return zero, storage.ErrCommitUnknown
	}
	return sha256.Sum256(want), nil
}
