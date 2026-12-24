//go:build fons_data

package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/modules/events"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/storage"
)

func decimal(n int64) string { return strconv.FormatInt(n, 10) }

type executionServices struct {
	running atomic.Int32
	errors  atomic.Int64
}

func (h *Host) workers(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	if !h.config.Events && !h.config.Tasks {
		close(done)
		return done
	}
	var wg sync.WaitGroup
	launch := func(step func(context.Context) (bool, error)) {
		h.data.execution.running.Add(1)
		wg.Go(func() {
			defer h.data.execution.running.Add(-1)
			const poll = 250 * time.Millisecond
			timer := time.NewTicker(poll)
			defer timer.Stop()
			for ctx.Err() == nil {
				again, err := step(ctx)
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					h.data.execution.errors.Add(1)
					timer.Reset(poll)
				} else if again {
					// A full successful turn is a hint, not a claim. Restart
					// the cadence so an empty probe cannot spend a stale tick.
					timer.Reset(poll)
					continue
				}
				select {
				case <-ctx.Done():
					return
				case <-timer.C:
				}
			}
		})
	}
	if h.config.Events {
		launch(h.pumpEvents)
	}
	if h.config.Tasks {
		launch(func(c context.Context) (bool, error) { return false, h.pumpTasks(c) })
	}
	go func() { wg.Wait(); close(done) }()
	return done
}
func (h *Host) pumpTasks(ctx context.Context) error {
	q := h.queue()
	ready, err := q.MayHaveWork(ctx)
	if err != nil || !ready {
		return err
	}
	var errs []error
	if _, e := q.RecoverOne(ctx); e != nil {
		errs = append(errs, e)
	}
	due, e := q.Due(ctx)
	if e != nil {
		return e
	}
	for _, id := range due {
		if _, e = q.Scan(ctx, id); e != nil {
			errs = append(errs, e)
		}
	}
	for range ex.Batch {
		a, e := q.Claim(ctx)
		if e != nil {
			return e
		}
		if a == nil {
			break
		}
		if e = q.RunLocal(ctx, *a, counterEffect); e != nil {
			return e
		}
	}
	return errors.Join(errs...)
}
func (h *Host) sourceIDs(ctx context.Context) ([]string, error) {
	ids := []string{"primary"}
	if r := h.data.registry; r != nil {
		status, e := r.Status(ctx)
		if e != nil {
			return nil, e
		}
		for _, s := range status.Sources {
			if s.ID != "primary" && s.State == "ready" {
				ids = append(ids, s.ID)
			}
		}
	}
	return ids, nil
}

func (h *Host) eventSource(ctx context.Context, id string) (*core.Domain, error) {
	if id == "primary" {
		return h.primary, h.primary.Check(ctx)
	}
	if h.data.registry == nil {
		return nil, invalid("source")
	}
	return h.data.registry.Domain(ctx, id)
}

func (h *Host) pumpEvents(ctx context.Context) (bool, error) {
	ids, e := h.sourceIDs(ctx)
	if e != nil {
		return false, e
	}
	full := false
	var errs []error
	for _, id := range ids {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		d, e := h.eventSource(ctx, id)
		if e != nil {
			errs = append(errs, e)
			continue
		}
		out, in := events.Outbox{Source: d}, h.inbox(d)
		ready, e := out.MayHaveWork(ctx)
		if e != nil {
			errs = append(errs, e)
			continue
		}
		if !ready {
			continue
		}
		claim, e := out.Claim(ctx)
		for sent := 1; e == nil && claim != nil; sent++ {
			deliveryErr := in.Consume(ctx, *claim)
			if deliveryErr != nil || sent == ex.Batch {
				// Do not take a lease we cannot send in this turn.
				e = errors.Join(deliveryErr, out.Finish(ctx, *claim, deliveryErr))
				if e == nil {
					full = true
				}
				break
			}
			claim, e = out.AcknowledgeAndClaim(ctx, *claim)
		}
		if e != nil {
			errs = append(errs, e)
		}
	}
	return full && len(errs) == 0, errors.Join(errs...)
}

func (h *Host) executionStatus(c context.Context) (any, error) {
	result := map[string]any{"workers": h.data.execution.running.Load(), "worker_errors": decimal(h.data.execution.errors.Load())}
	e := h.primary.Read(c, func(x context.Context, tx storage.Tx) error {
		if h.config.Events {
			var count int64
			if e := tx.QueryRow(x, `SELECT COALESCE(SUM(saved),0) FROM example_event_counts WHERE app_id=?`, h.config.App).Scan(&count); e != nil {
				return e
			}
			result["event_effects"] = decimal(count)
		}
		if h.config.Tasks {
			var effects, revision, expires, active, retained int64
			if e := tx.QueryRow(x, `SELECT increments,revision,expires_at,active,retained FROM example_counter,example_counter_grant,task_capacity WHERE example_counter.slot=1 AND example_counter_grant.slot=1 AND task_capacity.slot=1`).Scan(&effects, &revision, &expires, &active, &retained); e != nil {
				return e
			}
			result["task_effects"] = decimal(effects)
			result["grant_revision"] = decimal(revision)
			result["grant_expires_at_ms"] = decimal(expires)
			result["active_tasks"] = decimal(active)
			result["retained_tasks"] = decimal(retained)
		}
		return nil
	})
	return result, e
}
func (h *Host) executionCall(c context.Context, method string, raw json.RawMessage) (any, error) {
	if method == "execution.status" {
		if !h.config.Events && !h.config.Tasks {
			return nil, disabled()
		}
		if e := decode(raw, &struct{}{}); e != nil {
			return nil, e
		}
		return h.executionStatus(c)
	}
	if strings.HasPrefix(method, "task.") {
		if !h.config.Tasks {
			return nil, disabled()
		}
		return h.taskCall(c, method, raw)
	}
	if !h.config.Events {
		return nil, disabled()
	}
	switch method {
	case "event.resume":
		var v struct {
			ID      string `json:"source_id"`
			Event   string `json:"event_id"`
			Attempt int64  `json:"expected_attempt,string"`
		}
		if e := decode(raw, &v); e != nil {
			return nil, e
		}
		d, e := h.eventSource(c, v.ID)
		if e != nil {
			return nil, e
		}
		if e = (events.Outbox{Source: d}).Resume(c, recordConsumer, v.Event, v.Attempt); e != nil {
			return nil, e
		}
		return map[string]string{"resumed_event_id": v.Event}, nil
	case "event.retire":
		var v struct {
			ID        string `json:"source_id"`
			Namespace string `json:"source_namespace,omitempty"`
			Operation string `json:"operation_id"`
			Floor     int64  `json:"new_floor,string"`
		}
		if e := decode(raw, &v); e != nil {
			return nil, e
		}
		d, e := h.eventSource(c, v.ID)
		if e != nil {
			return nil, e
		}
		ns, e := h.eventNamespace(d, v.Namespace)
		if e != nil {
			return nil, e
		}
		if e = h.retireEvents(c, d, ns, v.Operation, v.Floor, nil); e != nil {
			return nil, e
		}
		return map[string]string{"confirmed_floor": decimal(v.Floor)}, nil
	case "event.status":
		var v struct {
			Namespace string `json:"source_namespace,omitempty"`
			ID        string `json:"source_id"`
		}
		if e := decode(raw, &v); e != nil {
			return nil, e
		}
		d, e := h.eventSource(c, v.ID)
		if e != nil {
			return nil, e
		}
		ns, e := h.eventNamespace(d, v.Namespace)
		if e != nil {
			return nil, e
		}
		var last, floor, ack, failed, attempt int64
		var eventID, code string
		e = d.Read(c, func(x context.Context, tx storage.Tx) error {
			if e := tx.QueryRow(x, `SELECT e.last_sequence,e.retention_floor,s.acknowledged_sequence FROM event_streams e JOIN event_subscriptions s ON e.app_id=s.app_id AND e.source_namespace=s.source_namespace AND e.stream_id=s.stream_id WHERE e.app_id=? AND e.source_namespace=? AND e.stream_id=? AND s.consumer_id=?`, d.AppID(), ns, recordStream, recordConsumer).Scan(&last, &floor, &ack); e != nil {
				return e
			}
			if e := tx.QueryRow(x, `SELECT COUNT(*) FROM outbox_deliveries WHERE app_id=? AND source_namespace=? AND consumer_id=? AND state='failed'`, d.AppID(), ns, recordConsumer).Scan(&failed); e != nil || failed == 0 {
				return e
			}
			return tx.QueryRow(x, `SELECT event_id,attempt,last_error_code FROM outbox_deliveries WHERE app_id=? AND source_namespace=? AND consumer_id=? AND state='failed' ORDER BY event_id LIMIT 1`, d.AppID(), ns, recordConsumer).Scan(&eventID, &attempt, &code)
		})
		result := map[string]string{"source_namespace": ns, "last_sequence": decimal(last), "retention_floor": decimal(floor), "acknowledged_sequence": decimal(ack), "failed": decimal(failed)}
		if failed > 0 {
			result["failed_event_id"] = eventID
			result["failed_attempt"] = decimal(attempt)
			result["last_error_code"] = code
		}
		return result, e
	default:
		return nil, fault.New("NOT_FOUND", "workspace.event")
	}
}

func (h *Host) eventNamespace(d *core.Domain, ns string) (string, error) {
	if ns == "" || ns == d.Namespace() {
		return d.Namespace(), nil
	}
	lineage, ok := strings.CutPrefix(ns, d.Ownership().StorageIdentity+".")
	if h.config.RecoveryLineage == "" || !ok || !storageID.MatchString(lineage) {
		return "", invalid("event.namespace")
	}
	return ns, nil
}

func (h *Host) retireEvents(ctx context.Context, d *core.Domain, ns, op string, floor int64, clock ex.Clock) error {
	out := events.Outbox{Source: d, Clock: clock}
	in := h.inbox(d)
	in.Namespace = ns
	return out.RetireNamespace(ctx, ns, recordStream, op, floor, map[string]events.Inbox{recordConsumer: in})
}
