# Windows amd64 私有 Go 预览包

[English](f4-windows-guide.md) | 简体中文

使用可信源码中的 `tests/f4/delivery.py`，指定 `--target windows/amd64`，通过独立可信渠道取得 SHA-256，解压到私有父目录下的新目录。保留 `manifest.json`。本地试用不授予分发权。默认框架 CLI 是 `bin\fons.exe`。独立笔记应用拥有自己的 Host 和 SQLite 数据库。

## 查询新建的笔记应用

在 Windows Server 2022 amd64 上进入解压目录，新开 PowerShell 7.4 或更高版本的会话。使用私有本地临时目录，两段命令在同一会话运行。两枚随机令牌只在进程环境和管道中使用。预期第 4 版程序先报告就绪，再返回记录 `one`、空文本和版本 `0`。输入结束时 Host 排空。重新打开时提供新凭据并省略 `-create`。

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

## 使用本地文件重建

使用 Go 1.26.0 和已预热的可信第三方下载缓存。私有 SDK 代理只包含实测提交对应伪版本的部分模块文件，不可写入共享缓存。以下参数与原 Windows 构建一致。可选 Web 构建用于比对。部署 Web 还需固定 UI 资源、回环适配器、会话管理及匹配的激活修订号。依赖清单和原始声明位于 `notices\`。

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

试用后关闭该会话。试用目录 `$work` 内有测试数据库、隔离缓存和重建的程序，须保持私有。

## 升级与回退

排空所有写入方。保留原程序及一致、已关闭的存储备份，包含残留 WAL，Web 还需匹配的 UI 目录及修订号。禁止只复制运行中的数据库主文件。在独立恢复副本上离线逐级执行 1 → 2 → 3 → 4。包内只有第 4 版。下一版程序使用 `-db <副本> -upgrade-from sha256:<上一程序摘要>`。第 4 版更换程序且保留原有表结构。同修订号的其他构建无法取代原程序。

选择提交前中断，用同一候选程序和原摘要继续。选择提交后重新打开时省略升级参数。切换客户端前核对权限、数据与旧回执。切换前如需回退，停止候选程序，将保留的程序和存储恢复到新目录并验证。不可用旧程序直接打开已升级的数据。切换后若需返回，须先单独核对后续写入及外部效果。
