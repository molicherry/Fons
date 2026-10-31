# F0 Windows arm64 probe. Run from a native Windows arm64 host.
# Usage: pwsh -File verify.ps1
$ErrorActionPreference = "Stop"

$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$moduleRoot = Split-Path -Parent $here
$evidence = Join-Path $moduleRoot "evidence"

$os = [System.Runtime.InteropServices.RuntimeInformation]::OSDescription
$arch = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()

if ($arch -ne "Arm64" -or $os -notmatch "Windows") {
    Write-Host "BLOCKED: this host is $os / $arch; F0 requires native Windows arm64."
    Write-Host "No result is recorded. Re-run this script on the target hardware."
    exit 2
}

Push-Location $moduleRoot
try {
    go version
    if ($LASTEXITCODE -ne 0) { throw "go toolchain not found" }

    New-Item -ItemType Directory -Force -Path $evidence | Out-Null
    go run ./p4-windows-arm64/smoke -wasm p2-processor/processor.wasm -out evidence/p4-windows-arm64.json
    if ($LASTEXITCODE -ne 0) { throw "smoke probe failed" }

    $result = Get-Content (Join-Path $evidence "p4-windows-arm64.json") -Raw | ConvertFrom-Json
    if ($result.verdict -ne "passed") { throw "probe verdict: $($result.verdict)" }
    Write-Host "PASSED: Windows arm64 native smoke recorded in evidence/p4-windows-arm64.json"
} finally {
    Pop-Location
}
