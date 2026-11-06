# F0 Windows arm64 probe. Run in native arm64 PowerShell on Windows arm64.
param(
    [string]$Out = "",
    [string]$CandidateMinimumOS = "Windows 11 arm64 (build 22000)",
    [int]$CandidateMinimumBuild = 22000
)
$ErrorActionPreference = "Stop"

$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$moduleRoot = Split-Path -Parent $here
if ($Out -eq "") { $Out = Join-Path $moduleRoot "evidence/p4-windows-arm64.json" }

$osArch = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()
$processArch = [System.Runtime.InteropServices.RuntimeInformation]::ProcessArchitecture.ToString()
$os = [System.Runtime.InteropServices.RuntimeInformation]::OSDescription

if ($osArch -ne "Arm64" -or $processArch -ne "Arm64" -or $os -notmatch "Windows") {
    Write-Host "BLOCKED: host is $os / os=$osArch / process=$processArch; native Windows arm64 is required."
    exit 2
}
if ([System.Environment]::OSVersion.Version.Build -lt $CandidateMinimumBuild) {
    throw "The observed Windows build is below the declared candidate minimum $CandidateMinimumBuild."
}

$savedGOOS = [Environment]::GetEnvironmentVariable("GOOS", "Process")
$savedGOARCH = [Environment]::GetEnvironmentVariable("GOARCH", "Process")
$hadGOOS = Test-Path Env:GOOS
$hadGOARCH = Test-Path Env:GOARCH
Push-Location $moduleRoot
try {
    $goVersion = (& go version)
    if ($LASTEXITCODE -ne 0) { throw "go toolchain not found" }
    $goOS = (& go env GOOS).Trim()
    if ($LASTEXITCODE -ne 0) { throw "cannot inspect GOOS" }
    $goArch = (& go env GOARCH).Trim()
    if ($LASTEXITCODE -ne 0) { throw "cannot inspect GOARCH" }
    $goHostOS = (& go env GOHOSTOS).Trim()
    if ($LASTEXITCODE -ne 0) { throw "cannot inspect GOHOSTOS" }
    $goHostArch = (& go env GOHOSTARCH).Trim()
    if ($LASTEXITCODE -ne 0) { throw "cannot inspect GOHOSTARCH" }
    if ($goOS -ne "windows" -or $goArch -ne "arm64" -or $goHostOS -ne "windows" -or $goHostArch -ne "arm64") {
        throw "go reports target=$goOS/$goArch host=$goHostOS/$goHostArch; both must be windows/arm64"
    }

    # Restore the caller's selectors even if guest compilation fails.
    try {
        $env:GOOS = "wasip1"
        $env:GOARCH = "wasm"
        & go build -o p2-processor/processor.wasm ./p2-processor/guest
        if ($LASTEXITCODE -ne 0) { throw "guest build failed" }
    } finally {
        if ($hadGOOS) { $env:GOOS = $savedGOOS } else { Remove-Item Env:GOOS -ErrorAction SilentlyContinue }
        if ($hadGOARCH) { $env:GOARCH = $savedGOARCH } else { Remove-Item Env:GOARCH -ErrorAction SilentlyContinue }
    }

    $evidenceDir = Split-Path -Parent $Out
    if ($evidenceDir) { New-Item -ItemType Directory -Force -Path $evidenceDir | Out-Null }
    & go run ./p4-windows-arm64/smoke -wasm p2-processor/processor.wasm -out $Out -minimum-os-candidate $CandidateMinimumOS -os-description $os
    if ($LASTEXITCODE -ne 0) { throw "smoke probe failed; see $Out" }

    $result = Get-Content $Out -Raw | ConvertFrom-Json
    $nativeRunner = [ordered]@{
        os_architecture = $osArch
        process_architecture = $processArch
        os_description = $os
        os_build = [System.Environment]::OSVersion.Version.Build
        go_host_os = $goHostOS
        go_host_arch = $goHostArch
        go_target_os = $goOS
        go_target_arch = $goArch
        launcher = "verify.ps1"
    }
    $result | Add-Member -NotePropertyName native_runner -NotePropertyValue $nativeRunner -Force
    [System.IO.File]::WriteAllText($Out, ($result | ConvertTo-Json -Depth 32) + "`n", [System.Text.UTF8Encoding]::new($false))
    if ($result.os -ne "windows" -or $result.arch -ne "arm64") {
        throw "probe reported $($result.os)/$($result.arch); refusing native arm64 acceptance"
    }
    if ($result.verdict -ne "passed") { throw "probe verdict: $($result.verdict)" }
    if ($result.native_acceptance.status -ne "passed") {
        Write-Host "BLOCKED: local probes passed but F0-E04 remains open: $($result.native_acceptance.reason)"
        exit 2
    }
    Write-Host "PASSED: $goVersion on native windows/arm64; evidence: $Out"
} finally {
    if ($hadGOOS) { $env:GOOS = $savedGOOS } else { Remove-Item Env:GOOS -ErrorAction SilentlyContinue }
    if ($hadGOARCH) { $env:GOARCH = $savedGOARCH } else { Remove-Item Env:GOARCH -ErrorAction SilentlyContinue }
    Pop-Location
}
