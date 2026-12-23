//go:build fons_data && !fons_web

package workspace

import (
	"context"
	"encoding/json"
	"fons.dev/fons/internal/storage"
)

const hasWeb = false

type webServices struct{}

func webMigration() storage.Migration                                         { return storage.Migration{} }
func (h *Host) startWeb(context.Context, string, bool) error                  { return disabled() }
func (h *Host) webAddress() string                                            { return "" }
func (h *Host) serveWeb(context.Context, chan<- error)                        {}
func (h *Host) drainWeb(context.Context) error                                { return nil }
func (h *Host) closeWeb()                                                     {}
func (h *Host) committed(json.RawMessage)                                     {}
func (h *Host) resetStreams()                                                 {}
func (h *Host) bindingsChanged()                                              {}
func (h *Host) webCall(context.Context, string, json.RawMessage) (any, error) { return nil, disabled() }
