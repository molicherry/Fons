//go:build !fons_web

package main

import (
	"context"
	"fons.dev/fons/sdk/host"
	"os"
)

func start(ctx context.Context, c host.Config, _ *policy) error {
	if os.Getenv("NOTEBOOK_WEB") != "" {
		return invalid()
	}
	return headless(ctx, c)
}
