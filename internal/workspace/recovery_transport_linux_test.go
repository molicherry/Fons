//go:build fons_media && fons_recovery && fons_data && fons_web && linux && amd64

package workspace

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"fons.dev/fons/internal/fault"
	rec "fons.dev/fons/internal/recovery"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/redis"
)

// Hold one direction of one private fixture connection until the caller
// returns. Do not close the connection to induce a failure, synthesize a
// database response, or let a late write through during cleanup.
type recoveryLink struct {
	armed     atomic.Bool
	held      atomic.Bool
	release   chan struct{}
	delivered chan struct{}
	stop      func()
}

func holdLink(t *testing.T, local, server string, facts, reply bool) *recoveryLink {
	t.Helper()
	ln, err := net.Listen("unix", local)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	link := &recoveryLink{release: make(chan struct{}), delivered: make(chan struct{}), stop: sync.OnceFunc(func() {
		cancel()
		_ = ln.Close()
		<-done
	})}
	t.Cleanup(link.stop)
	go func() {
		defer close(done)
		from, err := ln.Accept()
		if err != nil {
			return
		}
		defer from.Close()
		_ = ln.Close()
		to, err := (&net.Dialer{}).DialContext(ctx, "unix", server)
		if err != nil {
			return
		}
		defer to.Close()
		if reply {
			from, to = to, from
		}
		closeBoth := func() { _ = from.Close(); _ = to.Close() }
		defer context.AfterFunc(ctx, closeBoth)()
		reverse := make(chan struct{})
		go func() {
			defer close(reverse)
			_, _ = io.Copy(from, to)
		}()
		defer func() { closeBoth(); <-reverse }()
		r := bufio.NewReader(from)
		var buf [16384]byte
		queued := false
		for {
			var b []byte
			if facts {
				// Fixed RESP2 fixture. Hold the EXEC command, or the first
				// byte of the array returned after the queued HSET.
				line, e := r.ReadSlice('\n')
				if e != nil {
					return
				}
				b = line
				if !reply && strings.EqualFold(string(line), "exec\r\n") || reply && queued && string(line) == "*1\r\n" {
					link.armed.Store(true)
				}
				queued = string(line) == "+QUEUED\r\n"
			} else {
				n, e := r.Read(buf[:])
				if n == 0 || e != nil {
					return
				}
				b = buf[:n]
			}
			if link.armed.Load() {
				if !facts && !reply {
					// pgx sends this fixture's parameterless COMMIT as one
					// simple query. A stream read can stop part way through.
					const frame = "Q\x00\x00\x00\x0bCOMMIT\x00"
					if len(b) > len(frame) {
						return
					}
					if _, e := io.ReadFull(r, buf[len(b):len(frame)]); e != nil {
						return
					}
					b = buf[:len(frame)]
					if string(b) != frame {
						return
					}
				}
				link.held.Store(true)
				select {
				case <-ctx.Done():
					return
				case <-link.release:
					// The late case forwards only the pending command, once.
					// No bytes from client cleanup can follow it.
					if reply {
						return
					}
					if _, e := to.Write(b); e != nil {
						return
					}
					if e := to.(*net.UnixConn).CloseWrite(); e != nil {
						return
					}
					select {
					case <-reverse:
						close(link.delivered)
					case <-ctx.Done():
					}
				}
				return
			}
			if _, e := to.Write(b); e != nil {
				return
			}
		}
	}()
	return link
}

func checkHeldFacts(t *testing.T, id string, present bool, original rec.Owner) {
	t.Helper()
	ctx := t.Context()
	address := os.Getenv("FONS_FACTS")
	writer, e := redis.InspectWriter(ctx, address, id)
	if e != nil || (writer != "") != present {
		t.Fatal("unexpected fact writer", e)
	}
	if !present {
		return
	}
	c, e := pgx.Connect(ctx, os.Getenv("FONS_PRIMARY"))
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close(ctx)
	var o storage.Ownership
	e = c.QueryRow(ctx, `SELECT app_id, storage_identity, owner_lineage, owner_term, host_epoch
 FROM fons_ownership WHERE slot=1 AND format_version=1`).Scan(&o.AppID, &o.StorageIdentity, &o.OwnerLineage, &o.OwnerTerm, &o.HostEpoch)
	if e != nil || o.AppID != "cluster" || o.OwnerTerm != 1 || o.OwnerLineage == original.Lineage || o.HostEpoch == original.Epoch {
		t.Fatal("restored SQL owner", e)
	}
	image, e := redis.CaptureFacts(ctx, address, o, id)
	if e != nil || rec.Ownership(image.Owner) != rec.Ownership(o) || image.Objects != 1 || image.Receipts != 1 {
		t.Fatal("fact snapshot", e)
	}
	item, e := redis.InspectReceipt(ctx, address, o, id, writer, "paid")
	if e != nil || item.Revision != 1 || item.Key != "one" || string(item.Value) != `{"n":1}` {
		t.Fatal("restored receipt", e)
	}
}

// After a timeout, both an undelivered COMMIT and an undelivered reply
// require reconciliation. The final state may change after return.
func (p *recoveryCluster) partition(t *testing.T, verify RecoveryRequest, ops [2]string, id string, old rec.Owner) {
	t.Helper()
	for _, tc := range []struct {
		name, ref string
		slot      int
	}{
		{"extra", "FONS_SOURCE_EXTRA", 1},
		{"primary", "FONS_PRIMARY", 0},
		{"facts", "FONS_FACTS", -1},
	} {
		for _, direction := range []string{"request", "reply", "late"} {
			if !t.Run("link/"+tc.name+"/"+direction, func(t *testing.T) {
				reply := direction == "reply"
				facts := tc.slot < 0
				target := p.fresh(t)
				direct := os.Getenv(tc.ref)
				request := newBranch(t, verify)
				dir := t.TempDir()
				const pg = ".s.PGSQL.5432"
				local, server := filepath.Join(dir, pg), filepath.Join(p.socket, pg)
				if facts {
					local, server = filepath.Join(dir, "relay"), filepath.Join(target.Dir, "socket")
				} else {
					t.Setenv(tc.ref, strings.Replace(direct, url.QueryEscape(p.socket), url.QueryEscape(dir), 1))
				}
				link := holdLink(t, local, server, facts, reply)
				job := recoveryJob{RecoveryRequest: request}
				job.checkpoint = func(step string) error {
					if facts && step == "commit/primary" {
						// EmptyFacts already inspected this same service directly.
						t.Setenv(tc.ref, "unix://"+local)
					}
					if !facts && step == "rotated" {
						slot := job.slots[tc.slot]
						check := slot.Check
						slot.Check = func(ctx context.Context) error {
							if err := check(ctx); err != nil {
								return err
							}
							link.armed.Store(true)
							return nil
						}
					}
					return nil
				}
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				_, err := job.run(ctx, "restore")
				t.Setenv(tc.ref, direct)
				if !link.held.Load() || !errors.Is(err, storage.ErrCommitUnknown) {
					t.Fatal("missing ambiguous commit", link.held.Load(), err)
				}
				public := fault.Public(recoveryError(err))
				if public.Code != "COMMIT_UNKNOWN" || public.Reason != "workspace.commit" || public.Retry != "reconcile" {
					t.Fatal("unsafe retry advice", public.Code, public.Reason, public.Retry)
				}
				if direction == "late" {
					// While the original request is still in flight, only
					// earlier commits are visible to unrelated readers.
					checkPair(t, facts, tc.slot != 1, ops, false)
					checkHeldFacts(t, id, false, old)
					missing(t, filepath.Join(request.Root, "workspace.json"))
					close(link.release)
					select {
					case <-link.delivered:
					case <-time.After(3 * time.Second):
						t.Fatal("pending commit did not reach the service")
					}
				}
				link.stop()
				delivered := direction != "request"
				primary := facts || tc.slot == 0 && delivered
				extra := tc.slot != 1 || delivered
				paid := facts && delivered
				committedPair(t, primary, extra, ops)
				checkHeldFacts(t, id, paid, old)
				target.Kill()
				target.Start()
				checkHeldFacts(t, id, paid, old)
				missing(t, filepath.Join(request.Root, "workspace.json"))
				refuse(t, "check-restore", request)
				refuse(t, "restore", request)
				if _, e := Init(t.Context(), request.Root, Config{App: "cluster", Driver: "postgres"}); e == nil {
					t.Fatal("adopted partial target")
				}
				mustRecovery(t, "verify", verify)
				t.Logf("A11 cluster link=%s direction=%s code=%s retry=%s pending_checked=%t primary=%t extra=%t facts=%t restart=true published=false", tc.name, direction, public.Code, public.Retry, direction == "late", primary, extra, paid)
			}) {
				t.FailNow()
			}
		}
	}
}
