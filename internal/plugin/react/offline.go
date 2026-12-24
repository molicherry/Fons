//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package react

import (
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/plugin/artifact"
)

// ExpectBindings collects the slots claimed by each enabled release. The
// registry metadata must also match the independently verified flat image.
func ExpectBindings(p Profile, providers map[string]string, id string, raw []byte) error {
	var decl declaration
	if jsonwire.StrictDecode(raw, &decl) != nil || decl.ID != id || len(decl.Contributions) == 0 {
		return bad("registry")
	}
	for _, c := range decl.Contributions {
		slot, ok := p.Slots[c.Contract.ID]
		if !ok || c.Contract.Version != slot.Version || providers[c.Contract.ID] != "" {
			return bad("binding")
		}
		providers[c.Contract.ID] = id
	}
	return nil
}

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
