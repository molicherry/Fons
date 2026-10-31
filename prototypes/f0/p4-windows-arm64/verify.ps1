# F0 Windows arm64 probe. Run from a native Windows arm64 host.
# Usage: pwsh -File verify.ps1
$ErrorActionPreference = "Stop"

$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$moduleRoot = Split-Path -Parent $here
$evidence = Join-Path $moduleRoot "evidence"

$osArch = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()
$processArch = [System.Runtime.InteropServices.RuntimeInformation]::ProcessArchitecture.ToString()
$os = [System.Runtime.InteropServices.RuntimeInformation]::OSDescription

# A Windows arm64 OS can still run an x64 PowerShell or an x64 Go toolchain under
# emulation. Both the OS and the current process must be Arm64 before this counts.
if ($osArch -ne "Arm64" -or $processArch -ne "Arm64" -or $os -notmatch "Windows") {
    Write-Host "BLOCKED: host is $os / os=$osArch / process=$processArch; F0 requires native Windows arm64."
    exit 2
}

Push-Location $moduleRoot
try {
    $goVersion = (go version)
    $goOS = (go env GOOS).Trim()
    $goArch = (go env GOARCH).Trim()
    if ($goOS -ne "windows" -or $goArch -ne "arm64") {
        throw "go toolchain reports $goOS/$goArch; expected windows/arm64"
    }

    New-Item -ItemType Directory -Force -Path $evidence | Out-Null

    # Build the guest here so a clean checkout does not depend on untracked output.
    $env:GOOS = "wasip1"
    $env:GOARCH = "wasm"
    go build -o p2-processor/processor.wasm ./p2-processor/guest
    if ($LASTEXITCODE -ne 0) { throw "guest build failed" }
    Remove-Item Env:GOOS
    Remove-Item Env:GOARCH

    go run ./p4-windows-arm64/smoke -wasm p2-processor/processor.wasm -out evidence/p4-windows-arm64.json
    if ($LASTEXITCODE -ne 0) { throw "smoke probe failed" }

    $result = Get-Content (Join-Path $evidence "p4-windows-arm64.json") -Raw | ConvertFrom-Json
    if ($result.os -ne "windows" -or $result.arch -ne "arm64") {
        throw "probe reported $($result.os)/$($result.arch); refusing to record it as native arm64"
    }
    if ($result.verdict -ne "passed") { throw "probe verdict: $($result.verdict)" }

    Write-Host "PASSED: $goVersion on windows/arm64; evidence/p4-windows-arm64.json records os=$($result.os) arch=$($result.arch)"
} finally {
    Pop-Location
}
