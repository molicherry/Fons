//go:build fons_wasm && (linux || windows)

package app

import (
	"context"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/plugin"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
)

const ProcessorSupport = true

func openProcessors(ctx context.Context, db storage.Database, location string, recovery bool) (control.Repository, processorHost, core.Planner, error) {
	r, err := release()
	if err != nil {
		return nil, nil, nil, err
	}
	repo, err := sqlite.OpenProcessors(ctx, db, migrations(), seedFor(r), recovery)
	if err != nil {
		return nil, nil, nil, err
	}
	manager := plugin.New(repo, location+".plugins", headless.ProcessorSpec())
	return repo, manager, headless.ProcessorPlanner(manager), nil
}
