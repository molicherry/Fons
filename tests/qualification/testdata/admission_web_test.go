//go:build fons_web

package main

import (
	"errors"
	"os"
	"strings"
	"testing"

	"fons.dev/fons/sdk/host"
)

func TestWebProtocolAdmission(t *testing.T) {
	c, _, ctx := settings(t, "web-admission")
	c.SDK = "go/preview.1"
	pin := "sha256:" + strings.Repeat("7", 64)
	opts := host.WebOptions{Address: "127.0.0.1:8080", Command: put, Slot: "notes.page",
		Runtime: pin, PluginID: "editor", Plugin: pin}
	h, w, err := host.OpenWeb(ctx, c, opts)
	code(t, err, "UNSUPPORTED_VERSION")
	if _, stat := os.Stat(c.Database); h != nil || w != nil || !errors.Is(stat, os.ErrNotExist) {
		t.Fatal("old protocol acquired Web storage")
	}
}
