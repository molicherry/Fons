//go:build fons_recovery && fons_data && fons_web && (linux || windows)

// Package recovery implements the offline backup/v1 envelope. The application
// supplies its exact registry and validates each storage engine independently.
package recovery

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"

	"fons.dev/fons/internal/storage"
)

type Manifest struct {
	Schema      string      `json:"schema_version"`
	ID          string      `json:"backup_id"`
	App         string      `json:"app_id"`
	Created     string      `json:"created_at"`
	State       string      `json:"state"`
	Framework   Release     `json:"framework_release"`
	Application Release     `json:"application_release"`
	Owner       Owner       `json:"ownership"`
	Maintenance Maintenance `json:"maintenance"`
	Sources     []Source    `json:"sources"`
	Artifacts   []Artifact  `json:"artifacts"`
	Keys        []Key       `json:"keys"`
	Files       []File      `json:"file_objects"`
	Retention   Retention   `json:"retention"`
}
type Release struct {
	Version string `json:"version"`
	Digest  string `json:"digest"`
}
type Owner struct {
	Lineage string `json:"owner_lineage"`
	Term    int64  `json:"owner_term,string"`
	Epoch   string `json:"host_epoch"`
}

func Ownership(o storage.Ownership) Owner { return Owner{o.OwnerLineage, o.OwnerTerm, o.HostEpoch} }
func (o Owner) For(app, id string) storage.Ownership {
	return storage.Ownership{AppID: app, StorageIdentity: id, OwnerLineage: o.Lineage, OwnerTerm: o.Term, HostEpoch: o.Epoch}
}

type Maintenance struct {
	Operation string    `json:"operation_id"`
	Quiesced  string    `json:"write_quiesced_at"`
	Writers   []Writer  `json:"writers"`
	Pending   []Pending `json:"pending_operations"`
}
type Writer struct {
	ID       string `json:"writer_id"`
	State    string `json:"state"`
	Evidence string `json:"evidence_ref"`
}
type Pending struct {
	ID       string `json:"operation_id"`
	Source   string `json:"source_id"`
	State    string `json:"state"`
	Evidence string `json:"evidence_ref"`
}
type Source struct {
	ID            string   `json:"source_id"`
	Storage       string   `json:"storage_identity"`
	Driver        string   `json:"driver"`
	DriverVersion string   `json:"driver_version"`
	Service       *string  `json:"service_version"`
	Namespace     string   `json:"namespace"`
	Usage         string   `json:"usage"`
	Schema        []Schema `json:"schema_versions"`
	Snapshot      *string  `json:"snapshot_ref"`
	Digest        *string  `json:"digest"`
	Method        string   `json:"restore_method"`
	Watermark     *string  `json:"watermark"`
	Owner         *Owner   `json:"ownership"`
}
type Schema struct {
	Owner   string `json:"owner_id"`
	Version string `json:"schema_version"`
	Steps   []Step `json:"migrations"`
}
type Step struct {
	ID       string `json:"migration_id"`
	Checksum string `json:"checksum"`
}
type Artifact struct {
	ID       string   `json:"plugin_id"`
	Digest   string   `json:"release_digest"`
	Ref      string   `json:"artifact_ref"`
	Required []string `json:"required_by"`
}
type Key struct {
	ID        string `json:"key_id"`
	Algorithm string `json:"algorithm_version"`
	Ref       string `json:"recovery_ref"`
}
type File struct {
	Owner  string `json:"owner_id"`
	Ref    string `json:"object_ref"`
	Digest string `json:"digest"`
	Size   int64  `json:"size,string"`
}
type Retention struct {
	Commands  int64   `json:"command_retry_window_ms,string"`
	Events    int64   `json:"event_replay_window_ms,string"`
	Tasks     int64   `json:"task_recovery_window_ms,string"`
	Artifacts int64   `json:"artifact_compatibility_window_ms,string"`
	Floors    []Floor `json:"event_floors"`
}
type Floor struct {
	Namespace string `json:"source_namespace"`
	Stream    string `json:"stream_id"`
	Floor     int64  `json:"retention_floor,string"`
}

func Digest(data []byte) string {
	h := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(h[:])
}

// A migration checksum is bare hexadecimal. Snapshot and release digests
// are algorithm-qualified. Keep owner groups stable across both drivers.
func SchemaVersions(ms []storage.Migration) []Schema {
	var out []Schema
	indexes := map[string]int{}
	for _, m := range ms {
		i, ok := indexes[m.Owner]
		if !ok {
			i = len(out)
			indexes[m.Owner] = i
			out = append(out, Schema{Owner: m.Owner})
		}
		out[i].Version = m.ID
		out[i].Steps = append(out[i].Steps, Step{m.ID, Digest([]byte(m.SQL))[7:]})
	}
	slices.SortFunc(out, func(a, b Schema) int { return strings.Compare(a.Owner, b.Owner) })
	return out
}
