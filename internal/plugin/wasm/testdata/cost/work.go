// Package cost contains the identical business functions compiled for Go and WASI.
package cost

import "strings"

type Value struct {
	Task   string `json:"task"`
	Text   string `json:"text"`
	Stages uint32 `json:"stages"`
	Total  uint32 `json:"total"`
}

func Apply(v Value) Value {
	v.Stages++
	switch v.Task {
	case "validate":
		for i := 0; i < len(v.Text); i++ {
			b := v.Text[i]
			if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9') {
				return Value{}
			}
		}
		v.Total += uint32(len(v.Text))
	case "transform":
		v.Text = strings.ToUpper(v.Text)
	case "compute":
		// Sum the absolute changes at each of 32 different sample lags.
		for lag := 1; lag <= 32; lag++ {
			for i := lag; i < len(v.Text); i++ {
				d := int(v.Text[i]) - int(v.Text[i-lag])
				if d < 0 {
					d = -d
				}
				v.Total += uint32(d)
			}
		}
	default:
		return Value{}
	}
	return v
}
