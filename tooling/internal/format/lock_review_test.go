//go:build fons_install_review

package format

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func TestReviewLocks(t *testing.T) {
	orig, dest, version, sum := previousManifest, nextManifest, nextVersion, nextSum
	t.Cleanup(func() { previousManifest, nextManifest, nextVersion, nextSum = orig, dest, version, sum })
	p := Project{ProjectSchema, "ledger", "example.org/ledger", "headless", 1, SDK}
	first := Manifest{Tools: Candidate, Project: p}
	second := first
	second.Project.Revision++
	second.Tools = Installer
	previousManifest, nextManifest = Hash(first.Bytes()), Hash(second.Bytes())
	nextVersion = "v0.0.0-20261230000000-1234567890ab"
	nextSum = "h1:" + base64.StdEncoding.EncodeToString(make([]byte, 32))
	a, err := first.sdkLock()
	if err != nil || a.version != Version || a.checksum != Sum {
		t.Fatal("retained lock", err)
	}
	b, err := second.sdkLock()
	if err != nil || b.version != nextVersion || b.checksum != nextSum {
		t.Fatal("next lock", err)
	}
	mod, checksums := p.Locks()
	if !bytes.Equal(mod, a.mod) || !bytes.Equal(checksums, a.sum) ||
		!bytes.Equal(bytes.ReplaceAll(b.mod, []byte(nextVersion), []byte(Version)), mod) ||
		!bytes.Equal(bytes.ReplaceAll(bytes.ReplaceAll(b.sum, []byte(nextVersion), []byte(Version)), []byte(nextSum), []byte(Sum)), checksums) ||
		bytes.Contains(b.sum, []byte(Sum)) || bytes.Contains(b.mod, []byte(Version)) {
		t.Fatal("mixed or mutated module checksums")
	}
	for _, test := range []struct {
		input *string
		bad   string
	}{
		{&previousManifest, ""}, {&nextManifest, ""}, {&nextManifest, previousManifest},
		{&previousManifest, strings.Repeat("X", 64)}, {&nextVersion, ""}, {&nextVersion, Version},
		{&nextSum, ""}, {&nextSum, Sum}, {&nextSum, "h1:" + strings.Repeat("!", 44)},
	} {
		before := *test.input
		*test.input = test.bad
		for _, m := range []Manifest{first, second} {
			if _, err := m.sdkLock(); err == nil {
				t.Fatal("accepted partial or invalid pair")
			}
		}
		*test.input = before
	}
	for _, m := range []Manifest{first, second} {
		m.Project.ID = "other"
		if _, err := m.sdkLock(); err == nil {
			t.Fatal("changed project")
		}
	}
	second.Tools = Candidate
	nextManifest = Hash(second.Bytes())
	if _, err := second.sdkLock(); err == nil {
		t.Fatal("relabeled exercise package")
	}
}
