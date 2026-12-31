//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/plugin/artifact"
	rec "fons.dev/fons/internal/recovery"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/postgres"
	"fons.dev/fons/internal/storage/redis"
	"fons.dev/fons/internal/storage/sqlite"
)

// RecoveryRequest is for a local administrator, never a Host RPC. Credentials
// are obtained only through approved environment names and are never logged.
type RecoveryRequest struct {
	Root, Bundle, Host, KeyID, Pin, Operation string
	PinOut                                    string
	Evidence, EvidencePin                     string
	PurgeOwner, PurgeStorage, PurgeCount      string
	Stopped                                   bool
}
type RecoveryReport struct {
	Action       string          `json:"action"`
	Backup       string          `json:"backup_id"`
	Operation    string          `json:"operation_id"`
	App          string          `json:"app_id"`
	Pin          string          `json:"manifest_digest"`
	Host         string          `json:"source_host_digest"`
	Original     rec.Owner       `json:"original_ownership"`
	Restored     *rec.Owner      `json:"new_ownership,omitempty"`
	Databases    []databaseState `json:"verified_databases"`
	Artifacts    int             `json:"verified_releases"`
	Cache        bool            `json:"rebuild_cache"`
	Facts        *factState      `json:"verified_facts,omitempty"`
	Tasks        int64           `json:"retained_tasks,string"`
	Active       int64           `json:"active_tasks,string"`
	TaskEffects  int64           `json:"task_effects,string"`
	EventEffects int64           `json:"event_effects,string"`
	RenewGrant   bool            `json:"task_reauthorization_required"`
	Takeover     bool            `json:"facts_takeover_required"`
	Pending      int             `json:"pending_external"`
	Settled      int             `json:"confirmed_external"`
	EvidencePin  string          `json:"evidence_digest,omitempty"`
	Purged       *purgeResult    `json:"purged,omitempty"`
	Completed    string          `json:"completed_at"`
}

type recoveryJob struct {
	RecoveryRequest
	bundle     rec.Bundle
	manifest   rec.Manifest
	inventory  inventory
	slots      []*storage.OfflineSQL
	database   os.FileInfo
	checkpoint func(string) error
}

func (j *recoveryJob) point(c context.Context, step string) error {
	if err := c.Err(); err != nil {
		return err
	}
	if j.checkpoint != nil {
		return j.checkpoint(step)
	}
	return nil
}
func (j *recoveryJob) report(action string) RecoveryReport {
	x := j.inventory.State
	return RecoveryReport{Action: action, Backup: j.inventory.ID, Operation: j.Operation, App: x.Config.App, Pin: j.Pin, Host: j.inventory.Release,
		Pending: len(x.Pending), Original: j.manifest.Owner, Databases: x.Databases, Artifacts: len(j.manifest.Artifacts), Cache: x.Config.Cache, Facts: x.Facts, Tasks: x.Tasks, Active: x.Active, TaskEffects: x.Effects, EventEffects: x.EventEffects, Completed: timestamp()}
}
func (j *recoveryJob) closeSlots(failure *error) {
	for k := len(j.slots) - 1; k >= 0; k-- {
		j.slots[k].End(failure)
	}
	j.slots = nil
}

// RunRecovery confines all maintenance functionality to the separately
// compiled utility. The Host never receives backup keys or loads a dump.
func RunRecovery(ctx context.Context, action string, req RecoveryRequest) (RecoveryReport, error) {
	job := &recoveryJob{RecoveryRequest: req}
	result, err := job.run(ctx, action)
	return result, recoveryError(err)
}

func recoveryError(err error) error {
	var public *fault.Error
	switch {
	case err == nil:
		return nil
	case errors.Is(err, storage.ErrCommitUnknown):
		// A failed reply or directory sync can leave a visible marker.
		return fault.New("COMMIT_UNKNOWN", "workspace.commit")
	case errors.Is(err, storage.ErrOwnershipLost), errors.Is(err, local.ErrLocked), errors.Is(err, storage.ErrMigration):
		return normalize(err)
	case errors.As(err, &public):
		return public
	case errors.Is(err, storage.ErrSnapshotLimit):
		return fault.New("RESOURCE_EXHAUSTED", "recovery.size")
	case errors.Is(err, postgres.ErrOccupied), errors.Is(err, os.ErrExist):
		return fault.New("CONFLICT", "recovery.occupied")
	case errors.Is(err, postgres.ErrIdentity):
		return rec.Invalid("identity")
	case errors.Is(err, storage.ErrOfflineSession):
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		e := fault.New("NOT_READY", "recovery.sql-session")
		e.Retry = "after-change"
		return e
	}
	for _, kind := range mediaErrors {
		for _, cause := range kind.causes {
			if errors.Is(err, cause) {
				e := fault.New(kind.code, kind.reason)
				// Correct the underlying condition and use fresh destinations.
				e.Retry = "after-change"
				return e
			}
		}
	}
	return err
}

type mediaError struct {
	code, reason string
	causes       []error
}

func (j *recoveryJob) run(ctx context.Context, action string) (RecoveryReport, error) {
	var zero RecoveryReport
	if action != "backup" && action != "restore" && action != "purge-copy" && action != "verify" && action != "check-restore" || !filepath.IsAbs(j.Bundle) || filepath.Clean(j.Bundle) != j.Bundle {
		return zero, invalid("maintenance")
	}
	if j.PinOut != "" {
		if action != "backup" || j.PinOut == j.Bundle || !filepath.IsAbs(j.PinOut) || filepath.Clean(j.PinOut) != j.PinOut || artifact.CheckRoot(filepath.Dir(j.PinOut)) != nil || !separateTrees(j.Root, j.PinOut) {
			return zero, invalid("pin-out")
		}
		if _, e := os.Lstat(j.PinOut); !errors.Is(e, os.ErrNotExist) {
			return zero, invalid("pin-out")
		}
	}
	purge := action == "purge-copy" || action == "check-restore" && j.PurgeOwner != ""
	if purge {
		if !filepath.IsAbs(j.Host) || j.PurgeOwner == "" || j.PurgeStorage == "" || j.PurgeCount == "" {
			return zero, invalid("purge")
		}
	} else if j.PurgeOwner != "" || j.PurgeStorage != "" || j.PurgeCount != "" {
		return zero, invalid("purge")
	}
	if j.Evidence != "" || j.EvidencePin != "" {
		if action != "restore" && (action != "check-restore" || purge) || !filepath.IsAbs(j.Evidence) || filepath.Clean(j.Evidence) != j.Evidence || !artifact.IsRelease(j.EvidencePin) || !separateTrees(j.Evidence, j.Bundle) || !separateTrees(j.Root, j.Evidence) {
			return zero, invalid("evidence")
		}
	}
	if action == "verify" {
		if j.Root != "" || j.Stopped || j.Operation != "" {
			return zero, invalid("verify")
		}
	} else if !j.Stopped || !maintenanceID.MatchString(j.Operation) || !filepath.IsAbs(j.Root) || filepath.Clean(j.Root) != j.Root {
		return zero, invalid("maintenance")
	}
	if action != "verify" && !separateTrees(j.Root, j.Bundle) {
		return zero, invalid("recovery-paths")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if action == "backup" {
		if j.Pin != "" || !filepath.IsAbs(j.Host) {
			return zero, invalid("backup")
		}
		return j.create(ctx)
	}
	if !artifact.IsRelease(j.Pin) || artifact.CheckRoot(j.Bundle) != nil {
		return zero, rec.Invalid("pin")
	}
	m, e := rec.ReadManifest(j.Bundle, j.Pin)
	if e != nil {
		return zero, e
	}
	if len(m.Keys) != 1 || len(m.Files) != 1 || !storageID.MatchString(m.ID) {
		return zero, rec.Invalid("manifest")
	}
	j.manifest = m
	if j.bundle, e = rec.Bind(j.Bundle, m.ID, j.KeyID, os.Getenv("FONS_RECOVERY_KEY")); e != nil {
		return zero, e
	}
	if j.bundle.Key != m.Keys[0] {
		return zero, rec.Invalid("key-version")
	}
	if e = j.validate(ctx, true); e != nil {
		return zero, e
	}
	if j.Host != "" {
		if pin, err := hostDigest(j.Host, j.inventory.State.Config); err != nil || pin != j.inventory.Release {
			return zero, rec.Invalid("host-pin")
		}
	}
	if action == "verify" {
		j.Operation = j.inventory.Operation
		return j.report(action), nil
	}
	if purge {
		if e := j.checkPurge(); e != nil {
			return zero, e
		}
	}
	if action == "check-restore" {
		if purge {
			return j.checkRestore(ctx, "purge-copy")
		}
		return j.checkRestore(ctx, "restore")
	}
	return j.restore(ctx, action)
}

// A failed restore must never modify a verified bundle, even if the
// proposed new directory is beneath it through a parent directory alias.
func separateTrees(root, bundle string) bool {
	origin, dest := root, bundle
	if _, err := os.Lstat(bundle); err == nil {
		origin, dest = bundle, root
	}
	a, e := filepath.EvalSymlinks(origin)
	if e != nil {
		return false
	}
	b, e := filepath.EvalSymlinks(filepath.Dir(dest))
	if e != nil {
		return false
	}
	rel, e := filepath.Rel(a, filepath.Join(b, filepath.Base(dest)))
	if e != nil {
		return filepath.VolumeName(a) != filepath.VolumeName(b)
	}
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Do not let the normal alias-resolving instance lock create a sidecar
// elsewhere. PostgreSQL workspaces and fresh restores have no local DB.
func (j *recoveryJob) acquire() (*local.Lock, error) {
	path := Location(j.Root)
	info, err := recoveryDatabaseInfo(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	j.database = info
	return local.Acquire(path)
}

func (j *recoveryJob) checkDatabase() error {
	info, err := recoveryDatabaseInfo(Location(j.Root))
	if err != nil {
		return err
	}
	if j.database != nil && !os.SameFile(j.database, info) {
		return rec.Invalid("sqlite-path")
	}
	j.database = info
	return nil
}

func (j *recoveryJob) reserve(ctx context.Context, r databaseRef, v Config, data []byte, previousPID int32) (*storage.OfflineSQL, error) {
	h := Host{config: v}
	ms := h.inventoryFor(r)
	var s *storage.OfflineSQL
	var e error
	if r.Driver == "sqlite" {
		path := Location(j.Root)
		if data != nil {
			if e = local.PublishFile(path, data, 0600); e != nil {
				return nil, e
			}
		}
		if e = j.checkDatabase(); e != nil {
			return nil, e
		}
		s, e = sqlite.Offline(ctx, path, ms, data != nil)
		if e == nil {
			check := s.Check
			s.Check = func(c context.Context) error {
				if err := j.checkDatabase(); err != nil {
					return err
				}
				return check(c)
			}
		}
	} else {
		ref := "FONS_PRIMARY"
		if r.ID != "primary" {
			ref = r.Ref
		}
		s, e = postgres.Offline(ctx, os.Getenv(ref), r.ID == "primary", ms, data, previousPID)
	}
	if e != nil {
		return nil, fmt.Errorf("reserve %s: %w", r.ID, e)
	}
	j.slots = append(j.slots, s)
	return s, nil
}

// Re-read the actual SQL state under all reservations. This is used both on
// the original stores and on newly staged stores before ownership rotates.
func (j *recoveryJob) inspect(ctx context.Context, v Config) (applicationState, error) {
	h := Host{config: v}
	x := applicationState{Config: v}
	primary := j.slots[0].Conn
	refs, e := sourceInventory(ctx, primary, v)
	if e != nil {
		return x, e
	}
	if len(refs) != len(j.slots) {
		return x, rec.Invalid("sources")
	}
	for k, slot := range j.slots {
		db, e := h.inspectDatabase(ctx, slot.Conn, refs[k], slot.Service)
		if e != nil {
			return x, e
		}
		x.Databases = append(x.Databases, db)
	}
	e = x.inspectPrimary(ctx, primary)
	return x, e
}

func (j *recoveryJob) create(ctx context.Context) (_ RecoveryReport, failure error) {
	var zero RecoveryReport
	if e := artifact.CheckRoot(j.Root); e != nil {
		return zero, e
	}
	lock, e := j.acquire()
	if e != nil {
		return zero, e
	}
	defer lock.Close()
	raw, e := artifact.OfflineFile(j.Root, "workspace.json", 65536)
	var v Config
	if e != nil || jsonwire.StrictDecode(raw, &v) != nil || validateConfig(v, false) != nil {
		return zero, invalid("bootstrap")
	}
	if v.Driver == "sqlite" && j.database == nil {
		return zero, rec.Invalid("sqlite-path")
	}
	i := &j.inventory
	i.ID = core.Identity()
	i.Operation = j.Operation
	if i.Release, e = hostDigest(j.Host, v); e != nil {
		return zero, e
	}
	if j.bundle, e = rec.Bind(j.Bundle, i.ID, j.KeyID, os.Getenv("FONS_RECOVERY_KEY")); e != nil {
		return zero, e
	}
	defer j.closeSlots(&failure)
	first, e := j.reserve(ctx, primaryRef(v), v, nil, 0)
	if e != nil {
		return zero, e
	}
	refs, e := sourceInventory(ctx, first.Conn, v)
	if e != nil {
		return zero, e
	}
	for _, r := range refs[1:] {
		if _, e = j.reserve(ctx, r, v, nil, 0); e != nil {
			return zero, e
		}
	}
	if i.State, e = j.inspect(ctx, v); e != nil {
		return zero, e
	}
	x := &i.State
	own := x.Databases[0].Owner.For(v.App, v.StorageID)
	var facts redis.FactImage
	if f := x.Facts; f != nil {
		if facts, e = redis.CaptureFacts(ctx, os.Getenv("FONS_FACTS"), own, f.Storage); e != nil {
			return zero, e
		}
		f.Service, f.Owner, f.Objects, f.Receipts = facts.Service, rec.Ownership(facts.Owner), facts.Objects, facts.Receipts
	}
	i.Quiesced = timestamp()
	if e = artifact.NewPrivateSet(j.Bundle); e != nil {
		return zero, e
	}
	if e = x.webFiles(ctx, j.Root, j.Bundle, false); e != nil {
		return zero, e
	}
	save := func(id string, data []byte) error {
		file, e := j.bundle.Save(snapshotName(id), data)
		if e != nil {
			return e
		}
		i.Snapshots = append(i.Snapshots, file.Digest)
		return nil
	}
	for k, slot := range j.slots {
		data, err := slot.Snapshot(ctx)
		if err != nil {
			return zero, err
		}
		if err = save(refs[k].Storage, data); err != nil {
			return zero, err
		}
		if err = j.point(ctx, "snapshot/"+refs[k].ID); err != nil {
			return zero, err
		}
	}
	if x.Facts != nil {
		if e = save(x.Facts.Storage, facts.Data); e != nil {
			return zero, e
		}
	}
	i.Created = timestamp()
	metadata, e := json.Marshal(i)
	if e != nil || len(metadata) > rec.MaxMetadata {
		return zero, storage.ErrSnapshotLimit
	}
	index, e := j.bundle.Save(rec.InventoryName, metadata)
	if e != nil {
		return zero, e
	}
	if j.manifest, e = i.manifest(j.bundle.Key, index); e != nil {
		return zero, e
	}
	body, e := rec.EncodeManifest(j.manifest)
	if e != nil {
		return zero, e
	}
	j.Pin = rec.Digest(body)
	if j.PinOut != "" {
		if !separateTrees(j.Bundle, j.PinOut) {
			return zero, invalid("pin-out")
		}
		if e = artifact.NewPrivateSet(j.PinOut); e != nil {
			return zero, e
		}
		if e = local.PublishFile(filepath.Join(j.PinOut, rec.ManifestPinName), []byte(j.Pin+"\n"), 0600); e != nil {
			return zero, e
		}
	}
	if e = j.point(ctx, "before-manifest"); e != nil {
		return zero, e
	}
	if j.PinOut != "" {
		data, err := artifact.OfflineFile(j.PinOut, rec.ManifestPinName, 128)
		if err != nil || string(data) != j.Pin+"\n" || artifact.CheckSet(j.PinOut, []string{rec.ManifestPinName}) != nil {
			return zero, rec.Invalid("pin-out")
		}
	}
	if e = j.validate(ctx, false); e != nil {
		return zero, e
	}
	for _, s := range j.slots {
		if e = s.Check(ctx); e != nil {
			return zero, e
		}
	}
	if x.Facts != nil {
		// Redis has no cross-engine reservation. Bracket every other read
		// with comparable checked images on the same dedicated instance.
		again, err := redis.CaptureFacts(ctx, os.Getenv("FONS_FACTS"), own, x.Facts.Storage)
		if err != nil || !reflect.DeepEqual(facts, again) {
			return zero, rec.Invalid("facts-changed")
		}
	}
	if e = ctx.Err(); e != nil {
		return zero, e
	}
	if e = local.PublishFile(filepath.Join(j.Bundle, rec.ManifestName), body, 0600); e != nil {
		return zero, errors.Join(storage.ErrCommitUnknown, e)
	}
	if e = j.point(ctx, "manifest-published"); e != nil {
		return zero, errors.Join(storage.ErrCommitUnknown, e)
	}
	return j.report("backup"), nil
}

func (j *recoveryJob) validate(ctx context.Context, published bool) error {
	m := j.manifest
	var i inventory
	if e := j.bundle.Inventory(m.Files[0], &i); e != nil {
		return e
	}
	derived, e := i.manifest(j.bundle.Key, m.Files[0])
	if e != nil {
		return e
	}
	if !reflect.DeepEqual(m, derived) {
		return rec.Invalid("manifest-inventory")
	}
	x := &i.State
	v := x.Config
	names := []string{rec.InventoryName}
	if published {
		names = append(names, rec.ManifestName)
	}
	if v.RuntimePin != "" {
		names = append(names, "web")
	}
	if e = x.webFiles(ctx, j.Bundle, "", true); e != nil {
		return e
	}
	h := Host{config: v}
	for k, s := range derived.Sources {
		if s.Usage == "cache" {
			continue
		}
		if e = ctx.Err(); e != nil {
			return e
		}
		names = append(names, *s.Snapshot)
		data, e := j.bundle.Load(*s.Snapshot, *s.Digest, storage.MaxSnapshot)
		if e != nil {
			return e
		}
		switch s.Driver {
		case "sqlite":
			e = sqlite.InspectSnapshot(ctx, data, h.primaryMigrations(), func(conn *sql.Conn) error {
				d, e := h.inspectDatabase(ctx, conn, primaryRef(v), x.Databases[0].Service)
				if e != nil {
					return e
				}
				if !reflect.DeepEqual(d, x.Databases[0]) {
					return rec.Invalid("sqlite-snapshot")
				}
				return nil
			})
		case "postgres":
			e = postgres.InspectSnapshot(ctx, data, k == 0, h.inventoryFor(x.Databases[k].Ref))
		case "redis":
			image, err := redis.InspectFacts(data, m.Owner.For(v.App, v.StorageID), s.Storage)
			if err != nil {
				return err
			}
			if rec.Ownership(image.Owner) != x.Facts.Owner || image.Objects != x.Facts.Objects || image.Receipts != x.Facts.Receipts {
				return rec.Invalid("fact-count")
			}
		}
		if e != nil {
			return e
		}
	}
	if e = artifact.CheckSet(j.Bundle, names); e != nil {
		return e
	}
	if published {
		j.inventory = i
	} else if !reflect.DeepEqual(j.inventory, i) {
		return rec.Invalid("readback")
	}
	return nil
}
