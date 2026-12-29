//go:build fons_data

package tasks

import (
	"context"
	"encoding/json"
	"math"
	"strconv"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/storage"
)

type Schedule struct {
	ID         string `json:"schedule_id"`
	Template   Spec   `json:"task_template"`
	Expression string `json:"expression"`
	Zone       string `json:"timezone"`
	Policy     string `json:"misfire_policy"`
	Limit      int    `json:"catch_up_limit"`
	Enabled    bool   `json:"enabled"`
}

func (q Queue) SaveSchedule(ctx context.Context, v Schedule, expected int64) error {
	if !ex.Names(v.ID) || expected < 0 || expected == math.MaxInt64 {
		return fault.New("INVALID_ARGUMENT", "schedule.identity")
	}
	if _, err := parseCalendar(v); err != nil {
		return err
	}
	v.Template.Key = "firing"
	v.Template.Scope = "schedule"
	if _, err := v.Template.digest(); err != nil {
		return err
	}
	template, err := json.Marshal(v.Template)
	if err != nil {
		return err
	}
	return q.Source.Update(ctx, func(c context.Context, tx storage.Tx) error {
		if e := q.authorize(c, tx, v.Template, "schedule"); e != nil {
			return e
		}
		app := q.Source.AppID()
		now := q.Clock.Millis() / minute * minute
		if expected == 0 {
			// Serialize creation so all schedules fit in one Due batch.
			if err := ex.Changed(tx.Exec(c, "UPDATE task_capacity SET active=active WHERE slot=1")); err != nil {
				return err
			}
			var count int
			if err := tx.QueryRow(c, "SELECT count(*) FROM task_schedules WHERE app_id=?", app).Scan(&count); err != nil {
				return err
			}
			if count >= ex.Batch {
				return fault.New("RESOURCE_EXHAUSTED", "schedule.capacity")
			}
			return ex.Changed(tx.Exec(c, `INSERT INTO task_schedules(app_id,schedule_id,owner_id,task_contract,task_template,schedule_contract,expression,timezone,tzdb_version,misfire_policy,catch_up_limit,last_evaluated_at,next_run_at,revision,enabled) VALUES(?,?,?,?,?,'cron/v1',?,?,?,?,?,?,?,1,?) ON CONFLICT DO NOTHING`, app, v.ID, v.Template.Owner, v.Template.Contract, string(template), v.Expression, v.Zone, TZVersion, v.Policy, v.Limit, now, now+minute, v.Enabled))
		}
		return ex.Changed(tx.Exec(c, `UPDATE task_schedules SET task_template=?,expression=?,timezone=?,tzdb_version=?,misfire_policy=?,catch_up_limit=?,last_evaluated_at=?,next_run_at=?,revision=revision+1,enabled=? WHERE app_id=? AND schedule_id=? AND owner_id=? AND task_contract=? AND revision=?`, string(template), v.Expression, v.Zone, TZVersion, v.Policy, v.Limit, now, now+minute, v.Enabled, app, v.ID, v.Template.Owner, v.Template.Contract, expected))
	})
}

type ScanResult struct {
	ClockRollback bool     `json:"clock_rollback"`
	Watermark     int64    `json:"watermark_ms,string"`
	Firings       []string `json:"task_ids"`
}

func (q Queue) Scan(ctx context.Context, id string) (ScanResult, error) {
	var v Schedule
	v.ID = id
	var tz, raw string
	var from, rev int64
	app := q.Source.AppID()
	err := q.Source.Read(ctx, func(c context.Context, tx storage.Tx) error {
		return tx.QueryRow(c, `SELECT expression,timezone,tzdb_version,misfire_policy,catch_up_limit,last_evaluated_at,revision,enabled,task_template FROM task_schedules WHERE app_id=? AND schedule_id=?`, app, id).Scan(&v.Expression, &v.Zone, &tz, &v.Policy, &v.Limit, &from, &rev, &v.Enabled, &raw)
	})
	if err != nil {
		return ScanResult{}, err
	}
	if tz != TZVersion || from < 0 || from%minute != 0 || jsonwire.StrictDecode([]byte(raw), &v.Template) != nil {
		return ScanResult{}, fault.New("UNSUPPORTED_VERSION", "schedule.snapshot")
	}
	if err := v.Template.restoreFields(); err != nil {
		return ScanResult{}, err
	}
	now := q.Clock.Millis() / minute * minute
	out := ScanResult{Watermark: from, ClockRollback: now < from, Firings: []string{}}
	if !v.Enabled || now <= from {
		return out, nil
	}
	due, until, err := evaluate(ctx, v, from, now)
	if err != nil {
		return ScanResult{}, err
	}
	err = q.Source.Update(ctx, func(c context.Context, tx storage.Tx) error {
		if e := ex.Changed(tx.Exec(c, `UPDATE task_schedules SET last_evaluated_at=?,next_run_at=? WHERE app_id=? AND schedule_id=? AND revision=? AND enabled=TRUE AND last_evaluated_at=?`, until, until+minute, app, id, rev, from)); e != nil {
			return e
		}
		for _, at := range due {
			s := v.Template
			s.Key, _ = jsonwire.Digest([]string{id, strconv.FormatInt(rev, 10), strconv.FormatInt(at, 10)})
			taskID, e := q.Enqueue(c, tx, s)
			if e != nil {
				return e
			}
			_, e = tx.Exec(c, `INSERT INTO schedule_firings(app_id,schedule_id,schedule_revision,scheduled_at_utc,task_id) VALUES(?,?,?,?,?)`, app, id, rev, at, taskID)
			if e != nil {
				return e
			}
			out.Firings = append(out.Firings, taskID)
		}
		out.Watermark = until
		return nil
	})
	if err != nil {
		return ScanResult{}, err
	}
	return out, nil
}

// Due returns one finite batch. The caller decides worker cadence.
func (q Queue) Due(ctx context.Context) (ids []string, err error) {
	err = q.Source.Read(ctx, func(c context.Context, tx storage.Tx) error {
		rows, e := tx.Query(c, `SELECT schedule_id FROM task_schedules WHERE app_id=? AND enabled=TRUE AND next_run_at<=? ORDER BY next_run_at,schedule_id LIMIT 64`, q.Source.AppID(), q.Clock.Millis())
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if e = rows.Scan(&id); e != nil {
				return e
			}
			ids = append(ids, id)
		}
		return rows.Err()
	})
	return
}
