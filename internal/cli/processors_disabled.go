//go:build !fons_wasm || (!linux && !windows)

package cli

import "context"

func processorMaintenance(context.Context, invocation) (any, error) {
	return nil, invalid("cli.unknown-command")
}
