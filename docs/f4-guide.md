# Private Go preview for Linux amd64

English | [简体中文](f4-guide.zh-CN.md)

Use this package only in a trusted local trial. Obtain the ZIP digest from a trusted source separately. The inspection tool in the source checkout checks the digest and file inventory before writing into a new private directory. Keep the resulting `manifest.json`. It identifies the exact revision, application builds, checksums and native evidence. This preview grants no distribution rights.

## Try the notebook

In the extracted directory, `bin/fons` is the default framework example. The separate `bin/notebook` program embeds its own Host and owns a different database. Run the shell commands in the same Bash session. This trial needs Python 3.12 for temporary credentials. Keep credentials outside command arguments and permanent files.

```bash
set -eu
umask 077
package=$PWD
work=$(mktemp -d)
export NOTEBOOK_EDITOR=$(python3 -c 'import secrets; print(secrets.token_hex(32))')
export NOTEBOOK_READER=$(python3 -c 'import secrets; print(secrets.token_hex(32))')
printf '{"action":"query","name":"example.workspace.get","token":"%s","data":{"record_id":"one"}}\n' "$NOTEBOOK_READER" |
  "$package/bin/notebook" -db "$work/book.db" -create
unset NOTEBOOK_EDITOR NOTEBOOK_READER
```

The first line confirms readiness. The next returns the empty projection for `one`. EOF drains the Host. Omit `-create` when reopening. Do not share the slot between processes.

## Rebuild without the framework checkout

Use Go 1.26.0 on Linux amd64 and a previously populated, trusted Go download cache for third-party modules. The package includes the private SDK file proxy and independent source with exact locks. Never install the sparse preview in a shared module cache. These commands set a separate module cache and use only local files.

```bash
(
  cd "$package/template"
  export GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS= GOSUMDB=off
  export GONOPROXY=none GOPRIVATE= GOMAXPROCS=4
  cache=$(go env GOMODCACHE)
  export GOMODCACHE="$work/modules" GOCACHE="$work/cache"
  preview=$(python3 -c 'from pathlib import Path; print(Path("../proxy").resolve().as_uri())')
  third=$(python3 -c 'import sys; from pathlib import Path; print(Path(sys.argv[1]).resolve().as_uri())' "$cache/cache/download")
  GOPROXY="$preview" go mod download fons.dev/fons
  go mod edit -json | python3 -c 'import json,sys
for m in json.load(sys.stdin)["Require"]:
    if m["Path"] != "fons.dev/fons":
        print(m["Path"]+"@"+m["Version"])' |
    GOPROXY="$third" xargs -r go mod download
  export GOPROXY=off
  go mod verify
  go build -mod=readonly -trimpath -buildvcs=false -ldflags="-s -w" -o "$work/notebook" .
  cmp "$package/bin/notebook" "$work/notebook"
)
```

Use `-tags=fons_web` and a separate output file for the optional Web build. The bundle includes no UI runtime, browser, session or service configuration. Web deployment additionally requires matching pinned assets and a trusted loopback adapter. The reviewed dependency inventory and original notices are under `notices/`.

## Upgrade and return to the previous copy

Stop writes and drain the old program. Retain the exact old executable and its consistent closed database, including remaining WAL. Preserve the selected UI directory and activation revision for Web deployments. Work on a separate offline copy. Advance the example one revision at a time, from 1 to 2, 2 to 3 and 3 to 4. The packaged notebook is revision 4. It needs a new selection even though the third revision's schema is unchanged. Use the next executable with `-db <copy> -upgrade-from sha256:<old-executable-digest>`. Verify data, receipts and authorization before switching clients. If interrupted before selection, reopen with the same candidate and old digest. If already selected, omit `-upgrade-from`.

If checks fail before cutover, stop the candidate and reopen the retained pair on a fresh copy. Never start the old program on a migrated database. The old copy cannot recover writes accepted after cutover. Reconcile such writes before switching back. The private bundle only contains the current Linux programs. Earlier versions and consistent backups must already be available.
