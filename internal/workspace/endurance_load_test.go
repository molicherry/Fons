//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/modules/webapi"
)

type webTrial struct {
	*trial
	grant           webapi.Grant
	client          *http.Client
	binding, window string
}

func (w *webTrial) exchange(ctx context.Context, path string, v any) ([]byte, int, error) {
	method := "GET"
	var b []byte
	if v != nil {
		method = "POST"
		b = encoded(v)
	}
	address := w.h.webAddress()
	r, e := http.NewRequestWithContext(ctx, method, address+"/api/fons/v1/"+path, bytes.NewReader(b))
	if e != nil {
		return nil, 0, e
	}
	r.Header.Set("Origin", address)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+w.grant.Token)
	resp, e := w.client.Do(r)
	if e != nil {
		return nil, 0, e
	}
	defer resp.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 262145))
	return raw, resp.StatusCode, e
}

func (s *trial) session() *webTrial {
	t := s.t
	t.Helper()
	g, e := s.h.web.server.Issue(t.Context(), "life", "editor")
	if e != nil {
		t.Fatal(e)
	}
	win := s.call("record.window", args{})
	w := &webTrial{trial: s, grant: g, client: &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 32}, Timeout: 5 * time.Second}, window: fmt.Sprint(win["window_epoch"], ".", win["now_ms"], ".")}
	raw, code, e := w.exchange(t.Context(), "ui/manifest", nil)
	if e != nil || code != 200 {
		t.Fatal("manifest", code, e)
	}
	var view struct {
		Plugins []struct {
			Contributions []struct {
				ID       string `json:"binding_id"`
				Revision string `json:"binding_revision"`
			} `json:"contributions"`
		} `json:"plugins"`
	}
	if e = json.Unmarshal(raw, &view); e != nil {
		t.Fatal(e)
	}
	for _, p := range view.Plugins {
		for _, item := range p.Contributions {
			if item.ID == "workspace.editor" {
				w.binding = item.Revision
			}
		}
	}
	if w.binding == "" {
		t.Fatal("editor missing")
	}
	return w
}

func (w *webTrial) close() {
	w.t.Helper()
	defer w.client.CloseIdleConnections()
	if e := w.h.web.server.Revoke(w.t.Context(), w.grant.Session); e != nil {
		w.t.Fatal(e)
	}
	if _, code, e := w.exchange(w.t.Context(), "ui/manifest", nil); e != nil || code != http.StatusUnauthorized {
		w.t.Fatal("session not revoked", code, e)
	}
}

func (w *webTrial) write(ctx context.Context, id, text string) (int, []byte, error) {
	op := w.window + core.Identity()
	b := args{"operation_id": op, "contract_version": "1.0.0", "expected_bindings": args{"workspace.editor": w.binding},
		"input": args{"record_id": id, "expected_revision": "0", "text": text}}
	raw, status, e := w.exchange(ctx, "commands/example.transform.put", b)
	if e != nil || status != 200 {
		return status, raw, e
	}
	var r struct {
		ID     string     `json:"operation_id"`
		Status string     `json:"status"`
		Result projection `json:"result"`
	}
	if json.Unmarshal(raw, &r) != nil || r.Status != "succeeded" || r.ID != op || r.Result.ID != id || r.Result.Revision != 1 || r.Result.Text != strings.ToUpper(text) {
		return status, nil, loadFailure("result-mismatch")
	}
	return status, nil, nil
}

// The seed goes through the same HTTP, transaction, receipt and delivery
// paths as the measured load. It must survive the final recovery checks.
func (w *webTrial) batch(prefix string, concurrency, count int) args {
	t := w.t
	t.Helper()
	b := w.budget.Load
	text := strings.Repeat("j", b.Bytes)
	delays := make([]int64, count)
	failures := make([]error, count)
	var wg sync.WaitGroup
	work := make(chan int)
	start := w.clock.now()
	for range concurrency {
		wg.Go(func() {
			for i := range work {
				if t.Context().Err() != nil {
					failures[i] = t.Context().Err()
					continue
				}
				id := fmt.Sprintf("%s-%d", prefix, i)
				began := w.clock.now()
				code, response, e := w.write(t.Context(), id, text)
				delays[i] = w.clock.elapsed(began).Microseconds()
				if e != nil {
					failures[i] = e
				} else if code != 200 {
					failures[i] = rejectedWrite(code, response)
				} else if delays[i] <= 0 {
					failures[i] = loadFailure("invalid-interval")
				}
			}
		})
	}
	for i := range count {
		work <- i
	}
	close(work)
	tick := strings.HasPrefix(prefix, "tick.")
	var stop func() *cycleSnapshot
	if tick && count == concurrency && count == w.budget.Life.Writes {
		stop = watchCycle(w.h.data.publishers, time.Duration(b.P95*float64(time.Millisecond)))
	}
	wg.Wait()
	elapsed := w.clock.elapsed(start)
	var snapshot *cycleSnapshot
	if stop != nil {
		snapshot = stop()
	}
	if elapsed <= 0 {
		t.Fatal("invalid batch interval")
	}
	bad := 0
	for _, e := range failures {
		if e != nil {
			bad++
		}
	}
	slices.Sort(delays)
	if tick {
		// Retain each group's actual readings, including an over-budget one.
		// Serialize them once at exit, outside the measured request path.
		w.cycleUS = append(w.cycleUS, delays)
	}
	ms := func(p int) float64 { return float64(delays[(p*count-1)/100]) / 1000 }
	result := args{"name": prefix, "concurrency": concurrency, "requests": count, "seconds": elapsed.Seconds(), "throughput_rps": float64(count) / elapsed.Seconds(),
		"p50_ms": ms(50), "p95_ms": ms(95), "p99_ms": ms(99), "errors": bad, "error_rate": float64(bad) / float64(count)}
	if bad > b.Errors || ms(95) > b.P95 || ms(99) > b.P99 {
		w.result["violation"] = result
		w.result["load_outcomes"] = loadOutcomes(failures)
		if snapshot != nil {
			w.result["cycle_snapshot"] = snapshot
		}
		w.save()
		t.Fatalf("load exceeded %+v %v", result, w.result["load_outcomes"])
	}
	return result
}

func (s *trial) load() int {
	w := s.session()
	defer w.close()
	b := s.budget.Load
	for _, n := range b.Reject {
		if code, _, e := w.write(s.t.Context(), "reject", strings.Repeat("r", n)); e != nil || code != 429 {
			s.t.Fatal("oversize", n, code, e)
		}
		if s.call("record.get", args{"record_id": "reject"})["revision"] != "0" {
			s.t.Fatal("oversize write")
		}
	}
	s.result["rejected_bytes"] = b.Reject
	count := b.Initial
	s.result["seed"] = w.batch("seed", 8, b.Initial)
	s.save()
	measured := []args{}
	for _, n := range b.Concurrency {
		for r := 1; r <= b.Repeat; r++ {
			name := fmt.Sprintf("c%d-r%d", n, r)
			w.batch(name+"-warm", n, b.Warm)
			measured = append(measured, w.batch(name, n, b.Measured))
			count += b.Warm + b.Measured
		}
	}
	s.result["load"] = measured
	s.save()
	return count
}
