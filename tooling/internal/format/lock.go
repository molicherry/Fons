//go:build !fons_install_review

package format

import "errors"

const Installer = Candidate

func (m Manifest) sdkLock() (sdkLock, error) {
	if m.Tools != Candidate {
		return sdkLock{}, errors.New("unknown package or build contract")
	}
	return m.Project.originalLock(), nil
}
