//go:build windows && fons_service && fons_data

package main

import "fons.dev/fons/internal/workspace"

// Only the standalone program owns the process-wide driver logger.
func init() { workspace.ConfigureCommandOutput() }
