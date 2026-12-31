//go:build fons_install_review

// Assemble the two disposable Releasebook ZIPs with the production codec.
// The installer and this helper must have exactly the same linker pins.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"fons.dev/fons/tools/internal/format"
)

func assemble(dir, dest, other string) error {
	raw, err := format.Read(filepath.Join(dir, format.ManifestName), format.MaxManifest)
	if err != nil {
		return err
	}
	var m format.Manifest
	if err := format.Canonical(raw, &m, false); err != nil {
		return err
	}
	if err := m.Check(); err != nil {
		return err
	}
	files := format.Payload{}
	for _, e := range m.Entries {
		body, err := format.Read(filepath.Join(dir, e.Name), int64(e.Size))
		if err != nil {
			return err
		}
		files[e.Name] = body
	}
	if err := m.Inspect(files[m.Program()]); err != nil {
		return err
	}
	// Both binaries are also checked with their own manifests. Try each
	// under the other lock before the ZIP file checks can mask a mistake.
	foreign, err := format.Read(other, format.MaxProgram)
	if err != nil {
		return err
	}
	if err := m.Inspect(foreign); err == nil || err.Error() != "dependency outside starter lock: "+format.Module {
		return fmt.Errorf("expected a different linked SDK, got %v", err)
	}
	body, err := m.Encode(files)
	if err != nil {
		return err
	}
	return format.Write(dest, body, 0600)
}

func main() {
	if len(os.Args) != 4 {
		os.Exit(2)
	}
	if err := assemble(os.Args[1], os.Args[2], os.Args[3]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
