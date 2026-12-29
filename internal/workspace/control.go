//go:build fons_data || fons_web

package workspace

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fons.dev/fons/internal/controlwire"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
)

func decode(raw json.RawMessage, value any) error {
	if jsonwire.StrictDecode(raw, value) != nil {
		return invalid("params")
	}
	return nil
}
func (h *Host) status(ctx context.Context) map[string]any {
	result := map[string]any{"app_id": h.config.App, "primary": h.config.Driver, "storage_identity": h.config.StorageID, "host_epoch": h.raw.Ownership().HostEpoch, "web": h.webAddress(), "sources": h.config.Sources, "events": h.config.Events, "tasks": h.config.Tasks, "cache": h.config.Cache, "facts": h.config.Facts}
	if _, e := os.Lstat(filepath.Join(h.root, diagnosticName)); !os.IsNotExist(e) {
		result["shutdown_diagnostic"] = true
	}
	if e := h.primary.Check(ctx); e != nil {
		result["primary_ready"] = false
		result["error_code"] = fault.Public(e).Code
	} else {
		result["primary_ready"] = true
	}
	return result
}
func (h *Host) handle(parent context.Context, r controlwire.Request) (any, error) {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	a := actor{name: "deployment", edit: true}
	switch r.Method {
	case "status", "stop", "record.window":
		if e := decode(r.Params, &struct{}{}); e != nil {
			return nil, e
		}
		switch r.Method {
		case "status":
			return h.status(ctx), nil
		case "stop":
			h.stop()
			return map[string]bool{"stopping": true}, nil
		default:
			return h.window(ctx, a)
		}
	case "record.get":
		return h.read(ctx, a, r.Params)
	case "record.put":
		var v struct {
			ID    string          `json:"operation_id"`
			Input json.RawMessage `json:"input"`
		}
		if e := decode(r.Params, &v); e != nil {
			return nil, e
		}
		return h.invoke(ctx, a, v.ID, v.Input)
	case "record.cleanup":
		var v struct {
			Storage string `json:"storage_identity"`
		}
		if e := decode(r.Params, &v); e != nil {
			return nil, e
		}
		n, e := h.cleanupRecords(ctx, v.Storage, time.Now)
		if e != nil {
			return nil, e
		}
		return map[string]int64{"removed": n}, nil
	case "record.result":
		var v struct {
			ID string `json:"operation_id"`
		}
		if e := decode(r.Params, &v); e != nil {
			return nil, e
		}
		return h.result(ctx, a, v.ID)
	default:
		if strings.HasPrefix(r.Method, "web.") {
			if h.config.RuntimePin == "" {
				return nil, disabled()
			}
			return h.webCall(ctx, r.Method, r.Params)
		}
		if hasData {
			return h.dataCall(ctx, r.Method, r.Params)
		}
		return nil, fault.New("NOT_FOUND", "workspace.method")
	}
}
