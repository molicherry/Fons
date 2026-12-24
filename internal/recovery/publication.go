//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package recovery

import (
	"encoding/json"

	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/plugin/artifact"
)

const PublicationName = "recovery.aes"

// Publication authenticates an isolated copy after ownership rotation. It
// never replaces the independently trusted digest of the original manifest.
type Publication struct {
	Manifest  string   `json:"manifest"`
	Bootstrap string   `json:"bootstrap"`
	Report    string   `json:"report"`
	Databases []string `json:"databases"`
	Facts     string   `json:"facts,omitempty"`
}

func (b Bundle) SealPublication(root string, p Publication) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	b.Dir = root
	_, err = b.Save(PublicationName, data)
	return err
}

// The local proof has no independent pin after a lost reply. Authenticate it
// with the original backup ID and key, in a separate filename domain. Keep
// the independent digest requirement for every file loaded from the bundle.
func (b Bundle) ReadPublication(root string) (Publication, error) {
	var p Publication
	sealed, err := artifact.OfflineFile(root, PublicationName, MaxMetadata)
	if err != nil {
		return p, Invalid("publication")
	}
	raw, err := b.aead.Open(sealed[:0], nil, sealed, b.binding(PublicationName))
	if err != nil || jsonwire.StrictDecode(raw, &p) != nil {
		return Publication{}, Invalid("publication")
	}
	return p, nil
}
