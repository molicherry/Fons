//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/control/sources"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/plugin/artifact"
	"fons.dev/fons/internal/plugin/react"
	rec "fons.dev/fons/internal/recovery"
)

const (
	sqliteDriver = "modernc.org/sqlite@v1.61.0"
	pgDriver     = "github.com/jackc/pgx/v5@v5.12.0"
	redisDriver  = "github.com/redis/go-redis/v9@v9.23.0"
	runtimeID    = "@runtime"
	factsID      = "@facts"
	cacheID      = "@cache"
)

var maintenanceID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

// The framework and example are linked into a single executable. Inspect
// the nominated deployment file without executing it or storing its path.
func hostDigest(path string, v Config) (string, error) {
	if s, e := os.Lstat(path); e != nil || !s.Mode().IsRegular() {
		return "", rec.Invalid("host")
	}
	f, e := os.Open(path)
	if e != nil {
		return "", rec.Invalid("host")
	}
	defer f.Close()
	stat, e := f.Stat()
	if e != nil || !stat.Mode().IsRegular() || stat.Size() > 128<<20 {
		return "", rec.Invalid("host")
	}
	info, e := buildinfo.Read(f)
	if e != nil {
		return "", rec.Invalid("host")
	}
	if e = checkHostProfile(info, v); e != nil {
		return "", e
	}
	h := sha256.New()
	if n, e := io.Copy(h, io.NewSectionReader(f, 0, stat.Size())); e != nil || n != stat.Size() {
		return "", rec.Invalid("host")
	}
	return fmt.Sprintf("sha256:%x", h.Sum(nil)), nil
}

// A Windows service runs the same workspace under a distinct executable.
// Pin the file actually deployed. The management CLI is not a substitute.
func checkHostProfile(info *buildinfo.BuildInfo, v Config) error {
	var tags []string
	var platform string
	for _, s := range info.Settings {
		switch s.Key {
		case "-tags":
			tags = strings.FieldsFunc(s.Value, func(r rune) bool { return r == ',' || r == ' ' })
		case "GOOS":
			platform = s.Value
		}
	}
	web := slices.Contains(tags, "fons_web")
	data := slices.Contains(tags, "fons_data")
	switch info.Path {
	case "fons.dev/fons/cmd/fons-workspace":
	case "fons.dev/fons/cmd/fons-service":
		if platform != "windows" || !slices.Contains(tags, "fons_service") || !(web || data) {
			return rec.Invalid("host-profile")
		}
	default:
		return rec.Invalid("host")
	}
	if !web && v.RuntimePin != "" || !data && (v.Driver == "postgres" || v.Events || v.Tasks || v.Sources || v.Facts || v.Cache) {
		return rec.Invalid("host-profile")
	}
	return nil
}

func snapshotName(id string) string { return "source-" + id + ".aes" }
func timestamp() string             { return time.Now().UTC().Format(time.RFC3339Nano) }

// All file names, profiles and expected relationships are derived again
// from the sealed application inventory when reading a bundle.
type inventory struct {
	ID        string           `json:"backup_id"`
	Operation string           `json:"operation_id"`
	Quiesced  string           `json:"quiesced_at"`
	Created   string           `json:"created_at"`
	Release   string           `json:"host_digest"`
	State     applicationState `json:"state"`
	Snapshots []string         `json:"snapshot_digests"`
}

func (i inventory) manifest(key rec.Key, index rec.File) (rec.Manifest, error) {
	x := i.State
	v := x.Config
	var m rec.Manifest
	start, e1 := time.Parse(time.RFC3339Nano, i.Quiesced)
	end, e2 := time.Parse(time.RFC3339Nano, i.Created)
	if e1 != nil || e2 != nil || !strings.HasSuffix(i.Created, "Z") || !strings.HasSuffix(i.Quiesced, "Z") || start.After(end) || !storageID.MatchString(i.ID) || !maintenanceID.MatchString(i.Operation) || !artifact.IsRelease(i.Release) || validateConfig(v, false) != nil {
		return m, rec.Invalid("header")
	}
	n := len(x.Databases)
	if n == 0 || n > sources.MaxSources || x.Databases[0].Ref != primaryRef(v) || !v.Sources && n != 1 || (x.Facts != nil) != v.Facts {
		return m, rec.Invalid("sources")
	}
	if v.Facts {
		n++
	}
	if len(i.Snapshots) != n {
		return m, rec.Invalid("count")
	}
	for _, pin := range i.Snapshots {
		if !artifact.IsRelease(pin) {
			return m, rec.Invalid("digest")
		}
	}
	version := "workspace/v1"
	if v.RecoveryLineage != "" {
		version = "workspace/v2"
	}
	first := x.Databases[0].Owner
	if !validOwner(first) || v.RecoveryLineage != "" && first.Lineage != v.RecoveryLineage {
		return m, rec.Invalid("lineage")
	}
	m = rec.Manifest{
		Schema: "backup/v1", ID: i.ID, App: v.App, Created: i.Created, State: "complete",
		Framework: rec.Release{Version: "fons-workspace/v1", Digest: i.Release}, Application: rec.Release{Version: version, Digest: i.Release},
		Owner: first, Keys: []rec.Key{key}, Files: []rec.File{index}, Artifacts: []rec.Artifact{},
		Maintenance: rec.Maintenance{Operation: i.Operation, Quiesced: i.Quiesced, Pending: []rec.Pending{},
			Writers: []rec.Writer{{ID: "workspace", State: "stopped", Evidence: "local-slot/" + i.Operation}, {ID: "external", State: "stopped", Evidence: "operator/" + i.Operation}}},
		Retention: rec.Retention{Commands: headless.RetryWindowMS, Events: ex.RetentionMS, Tasks: ex.RetentionMS, Artifacts: react.Retention.Milliseconds(), Floors: []rec.Floor{}},
	}
	for k, s := range x.Pending {
		if !v.Tasks || !s.Valid(v.StorageID, first.Lineage) || k > 0 && x.Pending[k-1].ID >= s.ID || int64(len(x.Pending)) > x.Active {
			return m, rec.Invalid("pending")
		}
		m.Maintenance.Pending = append(m.Maintenance.Pending, rec.Pending{ID: s.ID, Source: "primary", State: "unknown", Evidence: "task_steps/" + s.ID + "/effect"})
	}
	h := Host{config: v}
	ids, refs, stores := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for j, d := range x.Databases {
		r := d.Ref
		if j > 0 && !validTarget(r) || ids[r.ID] || refs[r.Ref] || stores[r.Storage] || !storageID.MatchString(d.Window) || d.Owner != first || d.Service == "" || !v.Events && len(d.Streams) != 0 {
			return m, rec.Invalid("registry")
		}
		ids[r.ID], refs[r.Ref], stores[r.Storage] = true, true, true
		name := snapshotName(r.Storage)
		s := rec.Source{ID: r.ID, Storage: r.Storage, Driver: r.Driver, Namespace: "main", Usage: "business", Schema: rec.SchemaVersions(h.inventoryFor(r)), Owner: &d.Owner, Watermark: &d.Window, Snapshot: &name, Digest: &i.Snapshots[j]}
		if j == 0 {
			s.Usage = "control-business"
		}
		if r.Driver == "sqlite" {
			s.DriverVersion = sqliteDriver + "+" + d.Service
			s.Method = "sqlite-backup"
		} else {
			s.DriverVersion = pgDriver
			s.Service = &d.Service
			s.Method = "postgres-consistent-snapshot"
		}
		for _, st := range d.Streams {
			if !strings.HasPrefix(st.Namespace, r.Storage+".") || !storageID.MatchString(strings.TrimPrefix(st.Namespace, r.Storage+".")) || st.Floor < 1 || st.Floor-1 > st.Last {
				return m, rec.Invalid("stream")
			}
			m.Retention.Floors = append(m.Retention.Floors, rec.Floor{Namespace: st.Namespace, Stream: recordStream, Floor: st.Floor})
		}
		m.Sources = append(m.Sources, s)
		m.Maintenance.Writers = append(m.Maintenance.Writers, rec.Writer{ID: "sql/" + r.ID, State: "quiesced", Evidence: "reservation/" + r.Storage})
	}
	if f := x.Facts; f != nil {
		if !storageID.MatchString(f.Storage) || stores[f.Storage] || !validOwner(f.Owner) || f.Owner.Lineage != first.Lineage || f.Owner.Term > first.Term || f.Service == "" {
			return m, rec.Invalid("facts")
		}
		name := snapshotName(f.Storage)
		watermark := fmt.Sprint(f.Receipts)
		stores[f.Storage] = true
		m.Sources = append(m.Sources, rec.Source{ID: factsID, Storage: f.Storage, Driver: "redis", DriverVersion: redisDriver, Service: &f.Service, Namespace: "fons:facts:v1", Usage: "business", Schema: []rec.Schema{}, Owner: &f.Owner, Watermark: &watermark, Snapshot: &name, Digest: &i.Snapshots[n-1], Method: "redis-fact-snapshot"})
		m.Maintenance.Writers = append(m.Maintenance.Writers, rec.Writer{ID: "redis/facts", State: "quiesced", Evidence: "checked-hash/" + f.Storage})
	}
	if v.Cache {
		logical := rec.Digest([]byte("cache/" + v.StorageID))[7:39]
		if stores[logical] {
			return m, rec.Invalid("cache-id")
		}
		m.Sources = append(m.Sources, rec.Source{ID: cacheID, Storage: logical, Driver: "redis", DriverVersion: redisDriver, Namespace: "workspace", Usage: "cache", Schema: []rec.Schema{}, Method: "rebuild"})
	}
	if v.RuntimePin != "" {
		if !artifact.IsRelease(v.RuntimePin) {
			return m, rec.Invalid("runtime")
		}
		m.Artifacts = append(m.Artifacts, rec.Artifact{ID: runtimeID, Digest: v.RuntimePin, Ref: "web/" + v.RuntimePin[7:], Required: []string{"workspace"}})
	}
	if len(x.Releases) > 32 || len(x.Releases) > 0 && v.RuntimePin == "" {
		return m, rec.Invalid("releases")
	}
	pins := map[string]bool{v.RuntimePin: true}
	for _, w := range x.Releases {
		if !artifact.IsRelease(w.Pin) || pins[w.Pin] || !artifact.IsRelease(w.Manifest) || w.Plugin == "" || w.Plugin == runtimeID || len(w.Plugin) > 255 || !slices.Contains([]string{"enabled", "disabled", "retained"}, w.Selection) {
			return m, rec.Invalid("web")
		}
		pins[w.Pin] = true
		m.Artifacts = append(m.Artifacts, rec.Artifact{ID: w.Plugin, Digest: w.Pin, Ref: "web/" + w.Pin[7:], Required: []string{w.Selection}})
	}
	return m, nil
}

// Copy only registered releases. Byte-check registry metadata, including
// retained and disabled releases which may be needed during rollback.
func (x applicationState) webFiles(c context.Context, source, dest string, closed bool) error {
	if x.Config.RuntimePin == "" {
		return nil
	}
	dir := filepath.Join(source, "web")
	pins := []string{}
	for _, w := range append([]webRelease{{Pin: x.Config.RuntimePin}}, x.Releases...) {
		b, e := artifact.LoadFlat(c, dir, w.Pin)
		if e != nil {
			return e
		}
		if w.Plugin != "" && rec.Digest(b.Bytes("plugin.json")) != w.Manifest {
			return rec.Invalid("web-metadata")
		}
		if e = react.CheckImage(b, webProfile(), w.Plugin, w.Version); e != nil {
			return e
		}
		if dest != "" {
			if e = b.Publish(c, filepath.Join(dest, "web")); e != nil {
				return e
			}
		}
		pins = append(pins, w.Pin[7:])
	}
	if closed {
		return artifact.CheckSet(dir, pins)
	}
	return nil
}
