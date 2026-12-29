# Review the Go SDK source kit

English | [简体中文](f4-sdk-kit.zh-CN.md)

This private kit contains the complete module for `9b3845b`, the locked independent notebook template at revision 4, the exported API, verification report and original dependency notices. The module version is `v0.0.0-20261229033017-9b3845b41034`. Its Go sum is `h1:GNLntCNgCOH/CLHtM7RxlgZGA4YfnxvSf9ygGLTp2vU=`. The measured assembly protocol remains `go/preview.2`. Public Go v1 and distribution are withheld.

Verify the complete ZIP against a separately trusted digest before extracting in a new private directory. The included sums help detect changes after extraction. The kit contains no prebuilt application or Web assets. See the freeze decision in `docs/f4-freeze.md` in the repository. The evidence is stored separately in Git.

## Reproduce the locked builds

In the extracted directory, use Bash on Linux amd64, Python 3.12, Go 1.26.0 with a C compiler, and a trusted Go download cache populated from the locked third-party modules. Only the temporary subshell disables the public checksum database for local files. Do not change global Go settings or reuse the sparse preview cache.

```bash
set -euo pipefail
umask 077
sha256sum --check SHA256SUMS
work=$(mktemp -d)
(
  cd template
  export GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS= GOEXPERIMENT=
  export GOAMD64=v1 CGO_ENABLED=1 GOMAXPROCS=4
  export GONOPROXY=none GOPRIVATE= GOSUMDB=off
  test "$(go version)" = 'go version go1.26.0 linux/amd64'
  cache=$(go env GOMODCACHE)
  export GOMODCACHE="$work/modules" GOCACHE="$work/cache"
  preview=$(python3 -c 'from pathlib import Path; print(Path("../proxy").resolve().as_uri())')
  third=$(python3 -c 'import sys; from pathlib import Path; print(Path(sys.argv[1]).resolve().as_uri())' "$cache/cache/download")
  GOPROXY="$preview" go mod download fons.dev/fons
  go mod edit -json | python3 -c 'import json,sys
data = json.load(sys.stdin)
if data.get("Replace"):
    sys.exit("unexpected replacement")
for m in data["Require"]:
    if m["Path"] != "fons.dev/fons":
        print(m["Path"]+"@"+m["Version"])' |
    GOPROXY="$third" xargs -r go mod download
  export GOPROXY=off
  go mod verify
  go build -mod=readonly -trimpath -buildvcs=false -ldflags="-s -w" -o "$work/notebook" .
  go build -mod=readonly -trimpath -buildvcs=false -ldflags="-s -w" -tags=fons_web -o "$work/notebook-web" .
  go test -mod=readonly -count=1 -run '^TestIndependent(Hosts|Ingress|Batch|Pressure)$' .
)
sha256sum --check SHA256SUMS
sha256sum "$work/notebook" "$work/notebook-web"
```

Expected results on the measured Debian 13 builder are below. Different build hosts may produce different digests. Compare the exact program before using an existing database.

```
f5c1672060ac590479601e04cf5319bfc198c040bf0dc8f26ee754dc4a9fe472  notebook
051b8c8ba952e87067f397e76893f37897e4148bf12f0ecece4de67e27542040  notebook-web
```

Only use the template on a fresh slot. A matching revision number and API do not authorize replacing the previous program. Preserve the selected executable, closed database and any matching Web directory. Upgrading an existing installation requires a separately reviewed next application revision and the previous executable digest. The revision 5 exercise is a test fixture.
