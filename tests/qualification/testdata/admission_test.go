// Added to the independent client only during the module qualification.
package main

import (
	"errors"
	"os"
	"testing"

	fons "fons.dev/fons/sdk/go"
	"fons.dev/fons/sdk/host"
)

func TestProtocolAdmission(t *testing.T) {
	c, _, ctx := settings(t, "admission")
	if fons.SDK != "go/preview.2" {
		t.Fatal("unexpected SDK constant")
	}
	for _, id := range []string{"", "go/preview.0", "go/preview.3", "go/v1", "go/preview.2 "} {
		c.SDK = id
		h, err := host.Open(ctx, c)
		code(t, err, "UNSUPPORTED_VERSION")
		if _, stat := os.Stat(c.Database); h != nil || !errors.Is(stat, os.ErrNotExist) {
			t.Fatal("unreviewed protocol acquired storage")
		}
	}
	c.SDK = fons.SDK
	h := open(t, c)
	stop(t, h)
	_, err := h.Query(ctx, get, nil)
	code(t, err, "NOT_READY")
}
