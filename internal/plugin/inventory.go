//go:build fons_wasm

package plugin

import (
	"context"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/plugin/artifact"
)

// ValidateRegistry is shared by admission and offline recovery. A revoked
// grant or disabled member is a legitimate (blocked) durable choice.
func ValidateRegistry(spec Spec, state control.Registry) error {
	b := state.Binding
	if !validBinding(b.Mode, b.Providers) || b.ExtensionID != spec.Profile.Extension.ID || b.Version != spec.Profile.Extension.Version || b.Revision < 1 {
		return fault.New("NOT_READY", "plugin.binding")
	}
	for _, id := range b.Providers {
		if _, ok := state.Plugins[id]; !ok && id != spec.Profile.Builtin {
			return fault.New("DEPENDENCY_BLOCKED", "plugin.provider")
		}
	}
	for id, p := range state.Plugins {
		if !artifact.ValidID(id) || id != p.ID || id == spec.Profile.Builtin || !artifact.ValidRelease(p.Release) ||
			p.Desired != "enabled" && p.Desired != "disabled" || p.Revision < 1 || p.ConfigRevision < 1 || p.GrantRevision < 1 ||
			spec.validateGrants(p.Grants) != nil || spec.ValidateConfig(p.Config) != nil {
			return fault.New("NOT_READY", "plugin.control-invalid")
		}
	}
	return nil
}

// LoadRelease compares the registered bytes, including version and original
// manifests, rather than trusting the path or a human-readable version.
func LoadRelease(ctx context.Context, profile artifact.Profile, root string, r control.Release) (*artifact.Bundle, error) {
	b, err := artifact.Load(ctx, profile, root, r.PluginID, r.Release)
	if err != nil {
		return nil, err
	}
	if r.Manifest != string(b.Manifest) || r.Integrity != string(b.Integrity) || r.Version != b.Version {
		return nil, fault.New("DEPENDENCY_BLOCKED", "plugin.artifact-mismatch")
	}
	return b, nil
}

func ValidateSelection(p control.Plugin, b *artifact.Bundle) error {
	if !b.Configurable && !emptyConfig(p.Config) {
		return invalidChange()
	}
	return nil
}
