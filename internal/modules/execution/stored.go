//go:build fons_data

package execution

import (
	"encoding/json"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
)

// StoredField removes storage-only expansion before the caller validates a
// previously admitted field and its enclosing digest. Never use it at ingress.
// JSONB adds spaces. Encoding a template can expand one '<' into six bytes.
// Preserve the common path and the exact original size limits.
func StoredField(raw json.RawMessage, limit int) (json.RawMessage, error) {
	if len(raw) <= limit {
		return raw, nil
	}
	if len(raw) <= 6*limit {
		compact, err := jsonwire.Canonical(raw)
		if err == nil && len(compact) <= limit {
			return compact, nil
		}
	}
	return nil, fault.New("CONFLICT", "execution.stored-field")
}
