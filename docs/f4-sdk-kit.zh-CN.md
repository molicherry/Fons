# 复核 Go SDK 源码包

[English](f4-sdk-kit.md) | 简体中文

此私有包包含 `9b3845b` 的完整模块、锁定的独立笔记应用修订 4 模板、编译导出、复核报告及依赖原始声明。模块版本为 `v0.0.0-20261229033017-9b3845b41034`，Go 校验和为 `h1:GNLntCNgCOH/CLHtM7RxlgZGA4YfnxvSf9ygGLTp2vU=`。实测装配协议仍为 `go/preview.2`。暂不承诺公开 Go v1 或对外发行。

先通过独立可信渠道核对整个 ZIP 的摘要，再解压到全新私有目录。包内校验和用于检测解包后的变化。包内不含已构建的应用或 Web 资源。仓库中的 `docs/f4-freeze.zh-CN.md` 记录冻结结论，完整证据单独留在 Git 中。

## 复现锁定构建

在解压目录中执行。需 Linux amd64、Bash、Python 3.12、带 C 编译器的 Go 1.26.0 及已预热锁定第三方模块的可信 Go 下载缓存。仅在临时子 Shell 内为本地文件关闭公共校验和数据库。不要改变全局 Go 设置或复用精简预览的缓存。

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

以下为实测 Debian 13 构建机的预期结果。更换构建环境可能得到不同摘要。在访问已有数据库之前须核对具体程序。

```
f5c1672060ac590479601e04cf5319bfc198c040bf0dc8f26ee754dc4a9fe472  notebook
051b8c8ba952e87067f397e76893f37897e4148bf12f0ecece4de67e27542040  notebook-web
```

仅在全新槽位试用模板。即使修订号和 API 相同，也不能替换旧版程序。保留已选中的程序、停机后的数据库及适配的 Web 目录。升级已有部署需要另行评审下一应用修订及原程序摘要。修订 5 只用于测试。
