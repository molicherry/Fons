//go:build (fons_wasm || fons_web) && (linux || windows)

package artifact

import (
	"crypto/rand"
	"path/filepath"
)

func stageDirectory(parent string) (string, error) {
	stage := filepath.Join(parent, ".stage-"+rand.Text())
	return stage, createPrivateDir(stage)
}
