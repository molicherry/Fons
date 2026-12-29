//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"strconv"

	"fons.dev/fons/internal/modules/tasks"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/control/sources"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/plugin/artifact"
	"fons.dev/fons/internal/plugin/react"
	rec "fons.dev/fons/internal/recovery"
	"fons.dev/fons/internal/storage"
)

type databaseRef struct {
	ID      string `json:"source_id"`
	Storage string `json:"storage_identity"`
	Ref     string `json:"connection_ref"`
	Driver  string `json:"driver"`
}

type databaseState struct {
	Ref       databaseRef   `json:"ref"`
	Service   string        `json:"service"`
	Owner     rec.Owner     `json:"ownership"`
	Window    string        `json:"window"`
	Cutoff    int64         `json:"retired_before,string"`
	Windows   []string      `json:"receipt_windows"`
	Records   int64         `json:"records,string"`
	Revisions int64         `json:"revisions,string"`
	Receipts  int64         `json:"receipts,string"`
	Streams   []streamState `json:"streams"`
}

type streamState struct {
	Namespace string `json:"namespace"`
	Last      int64  `json:"last,string"`
	Floor     int64  `json:"floor,string"`
	Digest    string `json:"receipt_digest"`
}

type webRelease struct {
	Plugin    string `json:"plugin_id"`
	Pin       string `json:"pin"`
	Manifest  string `json:"metadata_digest"`
	Version   string `json:"version"`
	Selection string `json:"selection"`
}

type applicationState struct {
	Config       Config          `json:"config"`
	Databases    []databaseState `json:"databases"`
	Releases     []webRelease    `json:"releases"`
	Facts        *factState      `json:"facts"`
	Tasks        int64           `json:"tasks,string"`
	Active       int64           `json:"active,string"`
	Effects      int64           `json:"task_effects,string"`
	EventEffects int64           `json:"event_effects,string"`
	Pending      []tasks.Sent    `json:"pending_effects,omitempty"`
}
type factState struct {
	Storage  string    `json:"storage_identity"`
	Owner    rec.Owner `json:"ownership"`
	Service  string    `json:"service"`
	Objects  int       `json:"objects"`
	Receipts int       `json:"receipts"`
}

// Only fixed application SQL and approved local reference names are used.
// Never allow a backup to select a credential, DSN or table by arbitrary text.
var offlineRef = regexp.MustCompile(`^FONS_SOURCE_[A-Z][A-Z0-9_]{0,63}$`)
var operationID = regexp.MustCompile(`^[a-f0-9]{32}\.[0-9]{13}\.[a-f0-9]{32}$`)
var offlineSource = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,95}$`)

func primaryRef(v Config) databaseRef {
	return databaseRef{"primary", v.StorageID, "bootstrap", v.Driver}
}

func sourceInventory(c context.Context, db *sql.Conn, v Config) ([]databaseRef, error) {
	first := primaryRef(v)
	out := []databaseRef{first}
	if !v.Sources {
		return out, nil
	}
	rows, err := db.QueryContext(c, `SELECT app_id,source_id,driver_id,expected_storage_identity,connection_ref,usage,enabled,config_revision,namespace,owner_id FROM data_sources ORDER BY source_id LIMIT 9`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var r databaseRef
		var app, usage, namespace, owner string
		var active bool
		var version int64
		if err = rows.Scan(&app, &r.ID, &r.Driver, &r.Storage, &r.Ref, &usage, &active, &version, &namespace, &owner); err != nil {
			return nil, err
		}
		if app != v.App || !active || version != 1 || namespace != "main" || owner != "fons.sources" {
			return nil, rec.Invalid("source-state")
		}
		if r.ID == "primary" {
			if r != first || usage != "control-business" || found {
				return nil, rec.Invalid("primary")
			}
			found = true
		} else {
			if usage != "business" || !validTarget(r) || len(out) >= sources.MaxSources {
				return nil, rec.Invalid("source")
			}
			out = append(out, r)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if !found {
		return nil, rec.Invalid("primary")
	}
	if err = checkTrue(c, db, "binding", `SELECT COUNT(*)=2 FROM data_source_bindings WHERE app_id=$1 AND required=TRUE AND revision>0 AND ((owner_id=$2 AND binding_id=$3) OR (owner_id=$4 AND binding_id=$5))`, v.App, records.Owner, records.ID, reference.Owner, reference.ID); err != nil {
		return nil, err
	}
	return out, nil
}

func validTarget(r databaseRef) bool {
	return r.ID != "primary" && offlineSource.MatchString(r.ID) && r.Driver == "postgres" && storageID.MatchString(r.Storage) && offlineRef.MatchString(r.Ref)
}

func checkTrue(c context.Context, q *sql.Conn, what, stmt string, args ...any) error {
	var ok bool
	if err := q.QueryRowContext(c, stmt, args...).Scan(&ok); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if !ok {
		return rec.Invalid(what)
	}
	return nil
}

func checkLedger(c context.Context, q *sql.Conn, app string, r databaseRef, ms []storage.Migration) error {
	source := "primary"
	if r.ID != "primary" {
		source = r.Storage
	}
	m := map[[2]string]string{}
	for _, step := range ms {
		m[[2]string{step.Owner, step.ID}] = rec.Digest([]byte(step.SQL))[7:]
	}
	rows, err := q.QueryContext(c, `SELECT app_id,source_id,owner,migration_id,checksum,state FROM schema_migrations LIMIT 129`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var a, s, owner, id, hash, state string
		if err = rows.Scan(&a, &s, &owner, &id, &hash, &state); err != nil {
			return err
		}
		k := [2]string{owner, id}
		if app != a || s != source || state != "applied" || len(hash) != 64 || m[k] != hash {
			return storage.ErrMigration
		}
		delete(m, k)
	}
	if len(m) != 0 {
		return storage.ErrMigration
	}
	return rows.Err()
}

func (h *Host) inventoryFor(r databaseRef) []storage.Migration {
	if r.ID == "primary" {
		return h.primaryMigrations()
	}
	return h.businessMigrations(true, false)
}

func (h *Host) inspectDatabase(c context.Context, q *sql.Conn, r databaseRef, service string) (databaseState, error) {
	v := h.config
	x := databaseState{Ref: r, Service: service, Windows: []string{}, Streams: []streamState{}}
	table := "fons_ownership"
	if r.ID != "primary" {
		table = "source_ownership"
	}
	var app, physical string
	o := &x.Owner
	if err := q.QueryRowContext(c, "SELECT app_id,storage_identity,owner_lineage,owner_term,host_epoch FROM "+table+" WHERE slot=1 AND format_version=1").Scan(&app, &physical, &o.Lineage, &o.Term, &o.Epoch); err != nil {
		return x, err
	}
	if app != v.App || physical != r.Storage || !validOwner(*o) || v.RecoveryLineage != "" && o.Lineage != v.RecoveryLineage {
		return x, rec.Invalid("ownership")
	}
	if err := checkLedger(c, q, app, r, h.inventoryFor(r)); err != nil {
		return x, err
	}
	if err := q.QueryRowContext(c, `SELECT window_epoch,retired_before FROM fons_idempotency_windows WHERE app_id=$1 AND command_id=$2 AND retry_window_ms=$3`, app, headless.CommandID, headless.RetryWindowMS).Scan(&x.Window, &x.Cutoff); err != nil {
		return x, err
	}
	if !storageID.MatchString(x.Window) {
		return x, rec.Invalid("window")
	}
	if err := checkTrue(c, q, "receipt-scope", `SELECT (SELECT count(*) FROM fons_idempotency_windows)=1 AND NOT EXISTS(
 SELECT 1 FROM fons_command_receipts WHERE app_id<>$1 OR command_id<>$2 OR idempotency_scope<>$3 OR window_epoch<>substr(operation_id,1,32) OR outcome<>'succeeded' OR contract_version<>$4 OR length(request_digest)<>64)`, app, headless.CommandID, scope, headless.ContractVersion); err != nil {
		return x, err
	}
	if err := q.QueryRowContext(c, `SELECT COUNT(*),COALESCE(SUM(revision),0),(SELECT COUNT(*) FROM fons_command_receipts) FROM example_transform_records`).Scan(&x.Records, &x.Revisions, &x.Receipts); err != nil {
		return x, err
	}
	if x.Receipts > x.Revisions || x.Cutoff == 0 && x.Receipts != x.Revisions {
		return x, rec.Invalid("receipt-count")
	}
	rows, err := q.QueryContext(c, `SELECT DISTINCT window_epoch FROM fons_command_receipts ORDER BY window_epoch LIMIT 257`)
	if err != nil {
		return x, err
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		if err = rows.Scan(&s); err != nil {
			return x, err
		}
		if !storageID.MatchString(s) || len(x.Windows) >= 256 {
			return x, rec.Invalid("window-history")
		}
		x.Windows = append(x.Windows, s)
	}
	if err = rows.Err(); err != nil {
		return x, err
	}
	if err = latestReceipts(c, q, x); err != nil {
		return x, err
	}
	if err = retainedReceipts(c, q, x); err != nil {
		return x, err
	}
	if v.Events {
		x.Streams, err = outboxInventory(c, q, x, app, v.RecoveryLineage != "" && x.Owner.Term == 1)
	}
	return x, err
}
func validOwner(o rec.Owner) bool {
	return storageID.MatchString(o.Lineage) && storageID.MatchString(o.Epoch) && o.Term > 0
}

// Reconcile the latest durable receipt with the row it changed. A receipt
// may be absent only below an owner-advanced retention floor.
func latestReceipts(c context.Context, q *sql.Conn, x databaseState) error {
	rows, e := q.QueryContext(c, `SELECT b.record_id,b.text,b.revision,b.last_operation_id,r.result_json FROM example_transform_records b LEFT JOIN fons_command_receipts r ON b.app_id=r.app_id AND b.last_operation_id=r.operation_id`)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var id, body, op string
		var rev int64
		var raw sql.NullString
		if e = rows.Scan(&id, &body, &rev, &op, &raw); e != nil {
			return e
		}
		if !operationID.MatchString(op) || !validRecord(id, body, rev) {
			return rec.Invalid("record")
		}
		if !raw.Valid {
			issued, _ := strconv.ParseInt(op[33:46], 10, 64)
			if issued < x.Cutoff {
				continue
			}
			return rec.Invalid("missing-receipt")
		}
		var result projection
		if jsonwire.StrictDecode([]byte(raw.String), &result) != nil || result.ID != id || result.Revision != rev || result.Text != body {
			return rec.Invalid("receipt-effect")
		}
	}
	return rows.Err()
}

func releases(c context.Context, q *sql.Conn, v Config) ([]webRelease, error) {
	out := []webRelease{}
	if v.RuntimePin == "" {
		return out, checkTrue(c, q, "bindings", `SELECT count(*)=1 FROM extension_bindings`)
	}
	providers := map[string]string{}
	profile := webProfile()
	rows, err := q.QueryContext(c, `SELECT r.app_id,r.plugin_id,r.release,r.version,r.manifest_json,r.integrity_json,COALESCE(a.desired,'retained')
    FROM plugin_releases r LEFT JOIN plugin_activations a ON a.app_id=r.app_id AND a.plugin_id=r.plugin_id AND a.selected_release=r.release
    ORDER BY r.plugin_id,r.release LIMIT 33`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var app, meta, index string
		var r webRelease
		if err = rows.Scan(&app, &r.Plugin, &r.Pin, &r.Version, &meta, &index, &r.Selection); err != nil {
			return nil, err
		}
		if app != v.App || !artifact.IsRelease(r.Pin) || rec.Digest([]byte(index)) != r.Pin || r.Pin == v.RuntimePin || len(out) >= 32 {
			return nil, rec.Invalid("release")
		}
		if r.Selection == "enabled" {
			if e := react.ExpectBindings(profile, providers, r.Plugin, []byte(meta)); e != nil {
				return nil, e
			}
		}
		r.Manifest = rec.Digest([]byte(meta))
		out = append(out, r)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	slots, err := q.QueryContext(c, `SELECT extension_id,contract_version,provider_id FROM extension_bindings
		WHERE app_id=$1 AND extension_id<>$2`, v.App, headless.ExtensionID)
	if err != nil {
		return nil, err
	}
	defer slots.Close()
	for slots.Next() {
		var id, version, provider string
		if err = slots.Scan(&id, &version, &provider); err != nil {
			return nil, err
		}
		slot, ok := profile.Slots[id]
		want, claimed := providers[id]
		if !claimed {
			want = "unbound"
		}
		if !ok || slot.Version != version || provider != want {
			return nil, rec.Invalid("web-binding")
		}
		delete(providers, id)
	}
	if err = slots.Err(); err != nil {
		return nil, err
	}
	if len(providers) != 0 {
		return nil, rec.Invalid("web-binding")
	}
	return out, nil
}

func (x *applicationState) inspectPrimary(c context.Context, q *sql.Conn) error {
	v := x.Config
	if err := checkTrue(c, q, "control", `SELECT EXISTS(SELECT 1 FROM fons_meta WHERE app_id=$1 AND slot=1 AND framework_schema=1)
    AND (SELECT count(*) FROM module_selections)=1 AND (SELECT count(*) FROM module_configs)=1
    AND EXISTS(SELECT 1 FROM module_selections WHERE app_id=$1 AND module_id=$2 AND release='workspace/v1' AND desired='enabled')
    AND EXISTS(SELECT 1 FROM module_configs WHERE app_id=$1 AND module_id=$2 AND contract_version=$5 AND config_json='{}')
    AND EXISTS(SELECT 1 FROM extension_bindings WHERE app_id=$1 AND extension_id=$3 AND provider_id=$4 AND contract_version=$5)
    AND NOT EXISTS(SELECT 1 FROM runtime_operations WHERE state NOT IN ('succeeded','failed'))`, v.App, headless.ModuleID, headless.ExtensionID, headless.ProviderID, headless.ContractVersion); err != nil {
		return err
	}
	refs, e := sourceInventory(c, q, v)
	if e != nil {
		return e
	}
	if len(refs) != len(x.Databases) {
		return rec.Invalid("registry")
	}
	routes := map[string]string{}
	for i, d := range x.Databases {
		if refs[i] != d.Ref || d.Owner != x.Databases[0].Owner {
			return rec.Invalid("source-owner")
		}
		for _, w := range append(slices.Clone(d.Windows), d.Window) {
			if other, ok := routes[w]; ok && other != d.Ref.Storage {
				return rec.Invalid("window-collision")
			}
			routes[w] = d.Ref.Storage
			t := "workspace_window_routes"
			if w != d.Window {
				if v.RecoveryLineage == "" {
					return rec.Invalid("window-lineage")
				}
				t = "workspace_window_history"
			}
			var id string
			if e = q.QueryRowContext(c, "SELECT storage_identity FROM "+t+" WHERE app_id=$1 AND command_id=$2 AND window_epoch=$3", v.App, headless.CommandID, w).Scan(&id); e != nil || id != d.Ref.Storage {
				return rec.Invalid("route")
			}
		}
	}
	if e = checkTrue(c, q, "route-count", `SELECT count(*)=$1 FROM workspace_window_routes`, len(refs)); e != nil {
		return e
	}
	if x.Releases, e = releases(c, q, v); e != nil {
		return e
	}
	if v.Facts {
		x.Facts = &factState{}
		if e = q.QueryRowContext(c, `SELECT storage_identity FROM workspace_fact_store WHERE app_id=$1 AND initialized=TRUE`, v.App).Scan(&x.Facts.Storage); e != nil || !storageID.MatchString(x.Facts.Storage) {
			return rec.Invalid("facts-uninitialized")
		}
	}
	if v.Tasks {
		if e = checkTrue(c, q, "tasks", `SELECT EXISTS(SELECT 1 FROM example_counter_grant WHERE slot=1 AND revision<9223372036854775807)
         AND EXISTS(SELECT 1 FROM task_capacity WHERE slot=1 AND retained=(SELECT COUNT(*) FROM tasks)
         AND active=(SELECT COUNT(*) FROM tasks WHERE completed_at IS NULL))`); e != nil {
			return e
		}
		if e = q.QueryRowContext(c, `SELECT increments,retained,active FROM example_counter,task_capacity WHERE example_counter.slot=1 AND task_capacity.slot=1`).Scan(&x.Effects, &x.Tasks, &x.Active); e != nil {
			return e
		}
		if x.Pending, e = tasks.InspectTasks(c, q, v.App, v.StorageID, x.Databases[0].Owner.Lineage, func(s tasks.Spec) bool {
			spec := counterSpec(s.Key)
			if s.Scope == "schedule" {
				spec.Scope = s.Scope
			}
			expected, e := jsonwire.Digest(spec)
			actual, err := jsonwire.Digest(s)
			return e == nil && err == nil && expected == actual
		}); e != nil {
			return e
		}
		if e = checkTrue(c, q, "task-count", `SELECT COUNT(*)<=$1 FROM tasks WHERE state='succeeded' AND recovery_policy='idempotent_retry'`, x.Effects); e != nil {
			return e
		}
	}
	if v.Events {
		return x.checkInbox(c, q)
	}
	return nil
}
