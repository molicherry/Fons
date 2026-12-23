//go:build !fons_wasm || (!linux && !windows)

package app

import (
	"context"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
)

const ProcessorSupport = false

func processorLayout() backupLayout                    { return backupLayout{} }
func checkProcessorPaths(string, string, string) error { return nil }

func openProcessors(context.Context, storage.Database, string, bool) (control.Repository, processorHost, core.Planner, error) {
	return nil, nil, nil, fault.New("UNSUPPORTED_VERSION", "plugin.unavailable")
}
