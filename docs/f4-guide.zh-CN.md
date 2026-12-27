# Linux amd64 本地 Go 预览包

[English](f4-guide.md) | 简体中文

本包仅用于受控本地演练。通过独立的可信渠道取得 ZIP 摘要。源码检出中的检查工具会先核对摘要和文件清单，再写入新建的私有目录。请保留生成的 `manifest.json`，其中记录准确的源码修订、应用构建、校验和及原生证据。本预览不授予分发权。

## 试用笔记应用

解压目录中的 `bin/fons` 是默认框架示例。独立程序 `bin/notebook` 嵌入自己的 Host，使用独立数据库。在同一个 Bash 会话中运行下列命令。本演练使用 Python 3.12 生成临时凭据。凭据不写入命令行参数或持久文件。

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

首行确认就绪，下一行返回 `one` 的空投影。输入结束会排空 Host。重开时省略 `-create`。不能让多个进程共用同一槽位。

## 在框架检出之外重建

使用 Linux amd64 的 Go 1.26.0，并提前准备含第三方模块的可信 Go 下载缓存。本包附带私有 SDK 文件代理和精确锁定的独立源码。稀疏预览包不能安装到共享模块缓存中。以下命令设置独立模块缓存，只使用本地文件。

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

构建可选 Web 版本时，增加 `-tags=fons_web` 并指定独立输出文件。包内不含 UI 运行时、浏览器、会话或服务配置。部署 Web 还需匹配锁定的制品和可信回环适配器。依赖核查清单与原始声明位于 `notices/`。

## 升级与回退

停止写入并排空旧程序。保留准确的旧程序和已关闭的一致数据库，包括残留 WAL。Web 部署还要保留已选 UI 目录和激活修订号。仅对独立离线副本操作。示例每次升级一个修订，从 1 到 2、2 到 3，再从 3 到 4。包内笔记应用是修订 4。虽然沿用第三版的结构，仍需切换选择。用下一版程序执行 `-db <副本> -upgrade-from sha256:<旧程序摘要>`。切换客户端前核对数据、回执和授权。若在推进选择之前中断，用同一候选程序和旧摘要重开。若选择已经推进，省略 `-upgrade-from`。

如果切换前核查失败，停止候选程序，在旧库的新副本上用保留的旧程序重开。不能用旧程序打开已迁移的库。旧副本无法恢复切换后的新增写入，回切前须先对账。本地包只包含当前 Linux 程序，需要预先保留旧版程序和一致备份。
