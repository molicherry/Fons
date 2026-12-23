//go:build fons_wasm && (linux || windows)

package cli

import (
	"context"
	"strings"

	"fons.dev/fons/internal/app"
)

func processorMaintenance(ctx context.Context, inv invocation) (any, error) {
	f := inv.flags
	if inv.command == "database backup" {
		if f["out"] == "" || !validID(f["operation-id"], 128) {
			return nil, invalid("cli.backup-options")
		}
		pin, err := app.BackupPinned(ctx, inv.config, f["out"], f["operation-id"], f["from-release"])
		if err != nil {
			return nil, err
		}
		return map[string]any{"operation_id": f["operation-id"], "state": "succeeded", "effective": true, "manifest_pin": pin}, nil
	}
	if f["bundle"] == "" || f["location"] == "" {
		return nil, invalid("cli.missing-option")
	}
	source := f["from-release"]
	if inv.command == "database rollback" {
		source = f["to-release"]
	}
	return app.RestorePinned(ctx, strings.TrimPrefix(inv.command, "database "), f["bundle"], inv.config, f["location"], source, f["manifest-pin"])
}
