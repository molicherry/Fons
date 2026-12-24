//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package react

import "fons.dev/fons/internal/plugin/artifact"

// CheckImage shares the live compatibility checks, without attaching the
// release to a Host or changing observations. The empty ID denotes the shell.
func CheckImage(flat *artifact.Flat, p Profile, id, version string) error {
	if id == "" {
		return checkRuntime(flat)
	}
	if !validID(id) {
		return bad("release")
	}
	decl, err := checkPlugin(flat, id, p)
	if err != nil {
		return err
	}
	if decl.Version != version {
		return bad("version")
	}
	return nil
}
