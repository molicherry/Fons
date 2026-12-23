//go:build fons_wasm && (linux || windows)

package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/plugin"
	"fons.dev/fons/internal/plugin/artifact"
	"fons.dev/fons/internal/storage/sqlite"
)

type backupArtifact struct {
	Plugin     string `json:"plugin_id"`
	Pin        string `json:"release_digest"`
	Version    string `json:"version"`
	Ref        string `json:"artifact_ref"`
	RequiredBy string `json:"required_by"`
}

// The database digest covers the full control state. This bounded index
// additionally makes the source identity and exact restore set inspectable.
type processorIndex struct {
	StorageID string           `json:"storage_identity"`
	Lineage   string           `json:"owner_lineage"`
	Term      int64            `json:"owner_term,string"`
	Epoch     string           `json:"host_epoch"`
	Binding   int64            `json:"binding_revision,string"`
	Records   int64            `json:"records,string"`
	Receipts  int64            `json:"receipts,string"`
	Pending   int64            `json:"pending_operations,string"`
	Artifacts []backupArtifact `json:"artifacts"`
}

type processorFiles struct {
	index    processorIndex
	state    control.Registry
	releases []control.Release
}

func processorLayout() backupLayout {
	return backupLayout{schema: 2, migrations: sqlite.ProcessorMigrations(migrations()), files: &processorFiles{}}
}

func (p *processorFiles) capture(ctx context.Context, conn *sql.Conn, appID string) error {
	state, releases, err := sqlite.ReadProcessorSnapshot(ctx, conn, appID, seedFor("").Bindings[0])
	if err != nil {
		return fault.New("NOT_READY", "backup.plugin-state")
	}
	if err = plugin.ValidateRegistry(headless.ProcessorSpec(), state); err != nil {
		return err
	}
	index := processorIndex{Binding: state.Binding.Revision, Artifacts: make([]backupArtifact, 0, len(releases))}
	err = conn.QueryRowContext(ctx, `SELECT storage_identity,owner_lineage,owner_term,host_epoch,
		(SELECT count(*) FROM example_transform_records),
		(SELECT count(*) FROM fons_command_receipts),
		(SELECT count(*) FROM runtime_operations WHERE state NOT IN ('succeeded','failed'))
		FROM fons_ownership WHERE slot=1`).Scan(&index.StorageID, &index.Lineage, &index.Term, &index.Epoch, &index.Records, &index.Receipts, &index.Pending)
	if err != nil {
		return err
	}
	selected := 0
	for _, r := range releases {
		a, ok := state.Plugins[r.PluginID]
		if !ok || !artifact.ValidRelease(r.Release) {
			return fault.New("NOT_READY", "backup.plugin-release")
		}
		reason := "retained"
		if r.Release == a.Release {
			reason = a.Desired
			selected++
		}
		index.Artifacts = append(index.Artifacts, backupArtifact{r.PluginID, r.Release, r.Version, backupArtifacts + "/" + r.Release[7:], reason})
	}
	if selected != len(state.Plugins) {
		return fault.New("NOT_READY", "backup.plugin-selection")
	}
	p.index, p.state, p.releases = index, state, releases
	return nil
}

func (p *processorFiles) metadata() json.RawMessage {
	data, _ := json.Marshal(p.index)
	return data
}

// Only the live directory may contain orphaned staging/publication remnants.
// Iterate in ledger order, loading at most one bounded release at a time.
func (p *processorFiles) transfer(ctx context.Context, from, to string, exact bool) error {
	root, err := filepath.Abs(from)
	if err != nil {
		return err
	}
	pins := make([]string, len(p.releases))
	for i, r := range p.releases {
		pins[i] = r.Release
	}
	if exact {
		if err := artifact.ExactInventory(root, pins); err != nil {
			return err
		}
	}
	profile := headless.ProcessorSpec().Profile
	copyReleases := func(stage string) error {
		for _, r := range p.releases {
			if err := ctx.Err(); err != nil {
				return err
			}
			b, err := plugin.LoadRelease(ctx, profile, root, r)
			if err != nil {
				return err
			}
			if a := p.state.Plugins[r.PluginID]; a.Release == r.Release {
				if err = plugin.ValidateSelection(a, b); err != nil {
					return err
				}
			}
			if stage != "" {
				if err = b.Publish(ctx, profile, stage); err != nil {
					return err
				}
			}
		}
		if stage == "" {
			return nil
		}
		return artifact.ExactInventory(stage, pins)
	}
	if to == "" {
		return copyReleases("")
	}
	return artifact.PublishSet(ctx, to, copyReleases)
}
