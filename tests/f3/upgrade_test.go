//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package f3_test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"

	rec "fons.dev/fons/internal/recovery"
	"fons.dev/fons/internal/testdb"
)

type services struct{ primary, business, cache, facts string }

func fresh(t *testing.T, pg bool) services {
	var s services
	if pg {
		s.primary = testdb.Postgres(t)
	}
	s.business = testdb.Postgres(t)
	if runtime.GOOS == "linux" {
		s.cache = testdb.StartRedis(t, "cache").URL
		s.facts = testdb.StartRedis(t, "facts").URL
	}
	return s
}
func (s services) bind(t *testing.T) {
	t.Setenv("FONS_PRIMARY", s.primary)
	t.Setenv("FONS_SOURCE_EXTRA", s.business)
	t.Setenv("FONS_CACHE", s.cache)
	t.Setenv("FONS_FACTS", s.facts)
}

func TestNativeUpgrade(t *testing.T) {
	previous, current, tool := fixture(t, "PREVIOUS"), fixture(t, "HOST"), fixture(t, "TOOL")
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			t.Setenv("FONS_RECOVERY_KEY", "")
			pg := driver == "postgres"
			source, other := fresh(t, pg), fresh(t, pg)
			source.bind(t)
			shell := pin(t, "web")
			redis := source.facts != ""
			site := t.TempDir()
			cfg := obj{"app_id": "upgrade", "primary": driver, "sources": true, "events": true, "tasks": true, "facts": redis, "cache": redis, "runtime_dir": shell["path"], "runtime_release": shell["release"]}
			run(t, previous, "", true, cfg, "init", "-root", site)
			p := serve(t, previous, site)
			p.install()
			p.assets()
			p.call("source.register", obj{"operation_id": "register", "source_id": "extra", "connection_ref": "FONS_SOURCE_EXTRA"})
			p.call("source.rebind", obj{"operation_id": "bind", "owner_id": "example.transform", "binding_id": "records", "source_id": "extra", "expected_revision": "1"})
			first := p.put("0", "original")
			p.wait("event.status", obj{"source_id": "extra"}, "acknowledged_sequence", "1")
			p.call("task.grant", obj{"expected_revision": "1", "expires_at_ms": fmt.Sprint(time.Now().Add(time.Hour).UnixMilli())})
			task := p.call("task.submit", obj{"idempotency_key": "one"})
			p.wait("task.get", task, "state", "succeeded")
			fact := obj{"operation_id": "old", "key": "test", "expected_revision": "0", "value": obj{"n": 7}}
			if redis {
				id := p.call("facts.status", obj{})["storage_identity"]
				p.call("facts.open", obj{"storage_identity": id, "writers_stopped": true, "reconciled": true})
				p.call("facts.put", fact)
			}
			late := p.operation()
			oldEpoch := p.epoch
			stopped := []int64{p.stop()}

			keys := newCustody(t, tool)
			backup := func(site, exe, op, id string) (string, string) {
				bundle := filepath.Join(t.TempDir(), "set")
				receipt := filepath.Join(t.TempDir(), "receipt")
				create := run(t, tool, keys.load(id), true, nil, "backup", "-root", site, "-bundle", bundle, "-pin-out", receipt, "-host", exe, "-key-id", id, "-operation", op, "-writers-stopped")
				pin := create["manifest_digest"].(string)
				manifest := read(t, filepath.Join(bundle, rec.ManifestName))
				if string(read(t, filepath.Join(receipt, rec.ManifestPinName))) != pin+"\n" || rec.Digest(manifest) != pin || create["verified_releases"] != float64(3) {
					t.Fatal("manifest publication")
				}
				must(t, os.WriteFile(filepath.Join(fixture(t, "REPORT"), "manifest-"+driver+"-"+op+".json"), manifest, 0600))
				return bundle, pin
			}
			set, digest := backup(site, previous, "original", originalKey)
			services{}.bind(t)
			keys.verify(originalKey, "", set, digest, previous, "key")
			keys.verify(originalKey, keys.load(updatedKey), set, digest, previous, "authentication")
			key := keys.load(originalKey)
			run(t, tool, key, false, nil, "verify", "-bundle", set, "-key-id", originalKey, "-pin", digest, "-host", current)
			keys.verify(originalKey, key, set, digest, previous, "")
			other.bind(t)
			branch := filepath.Join(t.TempDir(), "branch")
			restore := []string{"restore", "-root", branch, "-bundle", set, "-pin", digest, "-host", previous, "-key-id", originalKey, "-operation", "upgrade", "-writers-stopped"}
			result := run(t, tool, key, true, nil, restore...)
			checkRestore := append([]string{"check-restore"}, restore[1:]...)
			if redis {
				// Even with a valid publication, missing facts must produce one
				// structured error and leave the unused target verifiable.
				t.Setenv("FONS_FACTS", "unix://"+filepath.Join(t.TempDir(), "private-facts.sock"))
				failed := run(t, tool, key, false, nil, checkRestore...)
				if failed["code"] != "NOT_READY" || failed["reason"] != "recovery.restored-facts" {
					t.Fatal("unexpected facts failure")
				}
				other.bind(t)
			}
			if !reflect.DeepEqual(run(t, tool, key, true, nil, checkRestore...), result) {
				t.Fatal("lost reply check changed report")
			}
			run(t, tool, key, false, nil, restore...)
			if result["task_reauthorization_required"] != true || result["facts_takeover_required"] != redis {
				t.Fatal("authorization inherited")
			}
			// The old binary sees an unknown bootstrap field before any service takeover.
			if r := run(t, previous, "", false, nil, "serve", "-root", branch); r["code"] != "INVALID_ARGUMENT" {
				t.Fatal("old binary", r["code"])
			}
			if redis {
				t.Setenv("FONS_CACHE", "unix://"+filepath.Join(t.TempDir(), "private-cache.sock"))
			}
			p = serve(t, current, branch)
			p.assets()
			if redis {
				display := p.call("cache.get", obj{"record_id": "hello"})
				if display["cached"] != false || display["data"].(obj)["text"] != "ORIGINAL" {
					t.Fatal("missing cache must read SQL")
				}
			}
			if p.epoch == oldEpoch {
				t.Fatal("epoch reused")
			}
			if p.call("record.result", obj{"operation_id": first["operation_id"]})["value"].(obj)["text"] != "ORIGINAL" {
				t.Fatal("old receipt")
			}
			stale := obj{"operation_id": late, "input": obj{"record_id": "hello", "expected_revision": "1", "text": "late"}}
			if r := run(t, current, "", false, stale, "call", "-root", branch, "record.put"); r["code"] != "CONFLICT" {
				t.Fatal("stale write")
			}
			if r := run(t, current, "", false, obj{"idempotency_key": "two"}, "call", "-root", branch, "task.submit"); r["code"] != "FORBIDDEN" {
				t.Fatal("grant revived")
			}
			if redis {
				s := p.call("facts.inspect", obj{})
				if s["attached"] != false {
					t.Fatal("writer attached automatically")
				}
				if r := p.call("facts.review", obj{"previous_writer": s["previous_writer"], "operation_id": "old"}); r["revision"] != "1" {
					t.Fatal("old fact")
				}
				p.call("facts.open", obj{"previous_writer": s["previous_writer"], "storage_identity": s["storage_identity"], "writers_stopped": true, "reconciled": true})
				if p.call("facts.put", fact)["revision"] != "1" {
					t.Fatal("duplicate fact")
				}
			}
			// Canary only. This isolated copy has not been exposed to production traffic.
			second := p.put("1", "canary")
			p.wait("event.status", obj{"source_id": "extra"}, "acknowledged_sequence", "1")
			if v := p.call("execution.status", obj{}); v["task_effects"] != "1" || v["event_effects"] != "2" {
				t.Fatal("side effects", v)
			}
			stopped = append(stopped, p.stop())
			if redis {
				if p.stderr.Len() != 0 {
					t.Fatal("unexpected diagnostics during cache fallback")
				}
				other.bind(t)
			}
			run(t, tool, key, false, nil, checkRestore...)
			next, nextPin := backup(branch, current, "updated", updatedKey)
			services{}.bind(t)
			keys.verify(updatedKey, "", next, nextPin, current, "key")
			keys.verify(updatedKey, key, next, nextPin, current, "authentication")
			rotated := keys.load(updatedKey)
			keys.verify(originalKey, rotated, next, nextPin, current, "key-version")
			keys.verify(updatedKey, rotated, next, nextPin, current, "")
			keys.verify(originalKey, keys.load(originalKey), set, digest, previous, "")
			rotation := keys.reopen(pg, redis, current, next, nextPin, first, second)
			source.bind(t)
			p = serve(t, previous, site)
			p.assets()
			if r := p.call("record.get", obj{"record_id": "hello"}); r["revision"] != "1" || r["text"] != "ORIGINAL" {
				t.Fatal("rollback corrupted original")
			}
			if p.call("record.put", first)["outcome"] != "succeeded" || p.call("execution.status", obj{})["event_effects"] != "1" {
				t.Fatal("rollback replay")
			}
			stopped = append(stopped, p.stop())
			report(t, "upgrade-"+driver, obj{"passed": true, "primary": driver, "postgres_source": true, "redis": redis, "releases": 3, "rollback_revision": 1, "isolated_revision": 2, "old_binary_blocked": true, "old_command_blocked": true, "independent_pin": true, "checked_publication": true, "unavailable_facts_checked": redis, "quiet_cache_fallback": redis, "used_copy_blocked": true, "reauthorization_required": true, "manifest_v1": digest, "manifest_v2": nextPin, "key_recovery": rotation, "stop_ms": stopped})
		})
	}
}
