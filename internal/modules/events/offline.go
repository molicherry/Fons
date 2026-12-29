//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package events

// ValidStored checks the original event fields with the normal
// publication digest. A historical stream keeps its original namespace.
func (e Event) ValidStored() bool {
	d, err := e.digest()
	return err == nil && d == e.Digest
}
