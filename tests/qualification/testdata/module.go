// Run only in a disposable copy of Go 1.26.0's cmd/vendor/golang.org/x/mod.
// This uses the publisher's Git archive rules, including nested module exclusions.
package main

import (
	"fmt"
	"log"
	"os"

	"golang.org/x/mod/module"
	"golang.org/x/mod/sumdb/dirhash"
	"golang.org/x/mod/zip"
)

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	if len(os.Args) != 6 {
		log.Fatal("expected repository, commit, module, pseudo-version and new output")
	}
	repo, revision, path, version, output := os.Args[1], os.Args[2], os.Args[3], os.Args[4], os.Args[5]
	m := module.Version{Path: path, Version: version}
	check(module.Check(path, version))
	short, err := module.PseudoVersionRev(version)
	check(err)
	if len(revision) != 40 || short != revision[:12] {
		log.Fatal("wrong source revision")
	}
	f, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	check(err)
	err = zip.CreateFromVCS(f, m, repo, revision, "")
	check(f.Close())
	check(err)
	_, err = zip.CheckZip(m, output)
	check(err)
	sum, err := dirhash.HashZip(output, dirhash.Hash1)
	check(err)
	fmt.Println(sum)
}
