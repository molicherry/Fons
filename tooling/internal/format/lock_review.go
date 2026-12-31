//go:build fons_install_review

package format

import (
	"bytes"
	"encoding/base64"
	"errors"
	"regexp"
	"strings"
)

const Installer = "exercise-only"

// Set only when linking a private installer. Empty or partial inputs must
// refuse BOTH packages. The ordinary installer excludes this file.
var previousManifest, nextManifest, nextVersion, nextSum string

var pseudoVersion = regexp.MustCompile(`^v0\.0\.0-[0-9]{14}-[0-9a-f]{12}$`)

func (m Manifest) sdkLock() (sdkLock, error) {
	version, sum := nextVersion, nextSum
	digest, err := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(sum, "h1:"))
	if !Digest.MatchString(previousManifest) || !Digest.MatchString(nextManifest) ||
		previousManifest == nextManifest || !pseudoVersion.MatchString(version) || version == Version ||
		!strings.HasPrefix(sum, "h1:") || len(sum) != len(Sum) || sum == Sum || err != nil || len(digest) != 32 {
		return sdkLock{}, errors.New("incomplete installer exercise pins")
	}
	p := m.Project
	if p.Template != "headless" || p.SDK != SDK {
		return sdkLock{}, errors.New("unexpected exercise project")
	}
	pin := Hash(m.Bytes())
	lock := p.originalLock()
	switch {
	case pin == previousManifest && p.Revision == 1 && m.Tools == Candidate:
		return lock, nil
	case pin == nextManifest && p.Revision == 2 && m.Tools == Installer:
		// Only the selected SDK changes. The go.mod sum and all other
		// dependency versions and checksums remain locked.
		old, next := []byte(Module+" "+Version), []byte(Module+" "+version)
		if bytes.Count(lock.mod, old) != 1 || bytes.Count(lock.sum, old) != 2 || bytes.Count(lock.sum, []byte(Sum)) != 1 {
			return sdkLock{}, errors.New("unexpected installer dependency locks")
		}
		lock.mod = bytes.ReplaceAll(lock.mod, old, next)
		lock.sum = bytes.ReplaceAll(lock.sum, old, next)
		lock.sum = bytes.Replace(lock.sum, []byte(Sum), []byte(sum), 1)
		lock.version, lock.checksum = version, sum
		return lock, nil
	default:
		return sdkLock{}, errors.New("unselected exercise manifest")
	}
}
