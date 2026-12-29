# Private Go preview for Windows amd64

English | [简体中文](f4-windows-guide.zh-CN.md)

Use the trusted source checkout's `tests/f4/delivery.py` with `--target windows/amd64`, a separately trusted SHA-256 and a new directory under a private parent. Keep `manifest.json`. This local trial grants no distribution rights. The packaged default framework CLI is `bin\fons.exe`. The separate notebook has its own Host and SQLite database.

## Query a new notebook

Open a fresh PowerShell 7.4 or later session in the extracted directory on Windows Server 2022 amd64. Use a private local temp directory and one session for both blocks. The two random tokens stay in the process environment and pipe. Expect revision 4 readiness and a result with record `one`, empty text and revision `0`. End of input drains the Host. Omit `-create` to reopen with fresh credentials.

```powershell
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$package = $PWD.Path
$work = [IO.Directory]::CreateTempSubdirectory('fons trial ').FullName
$env:NOTEBOOK_EDITOR = [Convert]::ToHexString([Security.Cryptography.RandomNumberGenerator]::GetBytes(32))
$env:NOTEBOOK_READER = [Convert]::ToHexString([Security.Cryptography.RandomNumberGenerator]::GetBytes(32))
try {
    $request = @{ action = 'query'; name = 'example.workspace.get'
                  token = $env:NOTEBOOK_READER; data = @{ record_id = 'one' } }
    $request | ConvertTo-Json -Compress | & "$package\bin\notebook.exe" -db "$work\book.db" -create
} finally {
    $request = $null
    $env:NOTEBOOK_EDITOR = $env:NOTEBOOK_READER = $null
}
```

## Rebuild with local files

Use Go 1.26.0 with a trusted, pre-populated third-party download cache. The private SDK proxy contains a sparse module with the measured commit's pseudo-version. Keep it out of shared caches. Match the original Windows build settings. The optional Web build is for comparison. A Web deployment also needs the pinned UI assets, a loopback adapter, session management and the matching activation revision. See `notices\` for the dependency inventory and original texts.

```powershell
$env:GOENV = 'off'
$env:GOWORK = 'off'
$env:GOTOOLCHAIN = 'local'
$env:GOFLAGS = $env:GOEXPERIMENT = $env:GOPRIVATE = ''
$env:GOSUMDB = 'off'
$env:GONOPROXY = 'none'
$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
$env:GOAMD64 = 'v1'
$env:CGO_ENABLED = '1'
$env:GOMAXPROCS = '4'
if ((go version) -ne 'go version go1.26.0 windows/amd64') { throw 'Toolchain mismatch' }
$cache = go env GOMODCACHE
$env:GOMODCACHE = "$work\modules"
$env:GOCACHE = "$work\cache"
$manifest = Get-Content -LiteralPath "$package\manifest.json" -Raw | ConvertFrom-Json
Push-Location -LiteralPath "$package\template"
try {
    $env:GOPROXY = [Uri]::new("$package\proxy").AbsoluteUri
    go mod download fons.dev/fons
    $modules = (go mod edit -json | ConvertFrom-Json).Require
    $third = @($modules | Where-Object Path -ne 'fons.dev/fons' | ForEach-Object { $_.Path + '@' + $_.Version })
    $env:GOPROXY = [Uri]::new("$cache\cache\download").AbsoluteUri
    go mod download @third
    $env:GOPROXY = 'off'
    go mod verify
    go build -mod=readonly -trimpath -buildvcs=false '-ldflags=-s -w' -o "$work\notebook.exe" .
    go build -mod=readonly -trimpath -buildvcs=false '-ldflags=-s -w' -tags=fons_web -o "$work\web.exe" .
    if ((Get-FileHash -LiteralPath "$work\notebook.exe").Hash -ne $manifest.builds.headless -or
        (Get-FileHash -LiteralPath "$work\web.exe").Hash -ne $manifest.builds.web -or
        (Get-FileHash go.mod).Hash -ne $manifest.locks.'go.mod' -or
        (Get-FileHash go.sum).Hash -ne $manifest.locks.'go.sum') { throw 'Rebuild mismatch' }
    'Both builds and locks match'
} finally {
    Pop-Location
}
```

Close this session after the trial. Keep the trial directory `$work` private. It contains the test database, isolated caches and rebuilt programs.

## Upgrade and rollback

Drain all writers. Retain the exact prior program and a consistent, closed backup of the slot, including any remaining WAL and, for Web, its matching UI directory and revision. Do not copy only a live database file. Work offline on a separate restored copy. Advance 1 → 2 → 3 → 4 one step at a time. Only revision 4 ships here. Use `-db <copy> -upgrade-from sha256:<previous-executable-digest>` with the next binary. Revision 4 changes the executable without changing the owner schema. A different build at the same revision cannot replace the previous program.

If interrupted before selection, resume with the same candidate and prior pin. After selection reopen without the upgrade flag. Verify permissions, data and prior receipts before switching clients. For pre-cutover rollback, stop the candidate, restore the retained pair to a new directory and verify it there. Never run the old program against upgraded data. Reconcile later writes and external effects separately before any post-cutover return.
