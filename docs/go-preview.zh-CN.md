# 嵌入本机 Fons Host

[English](go-preview.md) | 简体中文

[笔记应用](../examples/notebook/go.mod)是独立 Go 项目。它只从 Fons 导入[契约](../sdk/go/module.go)与[装配包](../sdk/host/host.go)。F3 预览使用 Go 1.26.0，每个 Host 使用一个本机 SQLite 文件。构建时固定源码版本。[F4 本地演练](f4-preview.zh-CN.md)介绍 API 清单和离线模板。[SDK 对比](f4-compatibility.zh-CN.md)覆盖 Linux 和 Windows Server 2022 amd64 上的两代预览协议。[源码冻结](f4-freeze.zh-CN.md)仅覆盖实测协议。精简预览和[完整模块复核包](f4-sdk-kit.zh-CN.md)需隔离缓存。公开 v1 仍待解决。

[Linux 证据](f3-preview.zh-CN.md#external-app)涵盖兼容配对、拒绝、背压、清理和资源开销。复现时使用[独立应用验收命令](f3-acceptance.zh-CN.md#application-run)。仅空闲诊断设置 `NOTEBOOK_IDLE_REPORT=1`，在输入 EOF 之后、排空之前额外读取一次任务数。

## 运行笔记应用

在已缓存依赖的临时检出目录中运行。开发时 `go.mod` 的替换项指向本地仓库。以下 Linux 示例使用私有目录。两个临时凭据只在本机环境和管道中传递。真实部署应使用凭据提供方。

```sh
cd examples/notebook
export GOWORK=off GOTOOLCHAIN=local
dir=$(mktemp -d)
go build -mod=readonly -trimpath -buildvcs=false -ldflags="-s -w" -o "$dir/notebook" .
export NOTEBOOK_EDITOR=$(openssl rand -hex 32)
export NOTEBOOK_READER=$(openssl rand -hex 32)
printf '{"action":"query","name":"example.workspace.get","token":"%s","data":{"record_id":"one"}}\n' "$NOTEBOOK_READER" |
  "$dir/notebook" -db "$dir/notes.db" -create
unset NOTEBOOK_EDITOR NOTEBOOK_READER
```

第一行报告就绪，之后每个请求行对应一个响应。输入结束后排空 Host。重开时省略 `-create`。`new` 接收命令名和输入并返回操作号。`invoke` 接收相同字段并加上 `operation_id`。`result` 接收命令名、操作号和目标。`query` 接收投影名和目标。每行单独携带 `token`，可设置不超过 3,000 的 `timeout_ms`。适配器拒绝达到扫描器 64 KiB 限制的消息。示例授权期限为一小时。参阅[处理器](../examples/notebook/main.go)及[输入契约](../examples/notebook/journal.go)。

### 在框架检出目录之外构建

在 Linux 离线构建第四版应用与本轮实测的 `go/preview.2` SDK 时，从仓库根目录开始。需要完整 Git 历史、Go 1.26.0、Python 3.12，Go 下载缓存应已包含锁定的第三方模块。临时目录须为仓库外的绝对路径。[导出工具](../tests/f3/notebook_build.py)还原实测源码和独立模块缓存，并删除开发用替换。应用使用自己的模块路径，从 Fons 只导入 `sdk/go` 和 `sdk/host`。

```sh
set -eu
notebook_dir=$(mktemp -d)
python3 -B - "$notebook_dir" <<'PY'
from pathlib import Path
import sys

sys.path.insert(0, "tests/f3")
from notebook_build import Consumer
from review_notebook import export_identity

app = "fea5beefe74e776785cc2a55e5d4ebfd50d0ceec"
bundle = Consumer(Path(sys.argv[1]), app, app)
pin = bundle.record["sdk"]
digest, sums = export_identity(app, pin["version"])
if digest != pin["zip_sha256"] or list(sums) != bundle.record["sdk_checksums"]:
    raise SystemExit("SDK export changed")
print(pin["version"], pin["zip_sha256"])
PY
(
  cd "$notebook_dir/consumer"
  export GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS= GOPROXY=off
  export GOMODCACHE="$notebook_dir/modules"
  go mod verify
  go build -mod=readonly -trimpath -buildvcs=false -ldflags="-s -w" -o "$notebook_dir/notebook" .
)
go version -m "$notebook_dir/notebook"
```

输出中可核对 `fons.dev/fons` 的版本与校验和。运行前面的示例时可使用 `$notebook_dir/notebook` 和新数据库。预览缓存应保持隔离。测试导出仅含仓库的部分内容，不能装入共享 Go 缓存。实际部署时请随槽位保留原程序及摘要。本次实测无界面程序的 SHA-256 为 `5412f41432dc44e5afabc2d08116b8d6c30966e4c7fb9ba64896fd616c2d0cbd`。摘要仅在 Linux amd64 相同工具链和参数下可比。

## 构建应用

1. 向 `host.Open` 提供应用 ID、SDK 协议、制品修订号、固定数据库路径和模块。只对不存在的文件使用 `Create`。提供本地、线程安全的认证与授权函数。凭据留在适配器内部。通过 `ChangeAccess` 执行与提交有序的短内存更新。

2. 声明显式模块版本、必要依赖与追加式迁移脚本。通过 `Scope` 注册有界工作与清理回调。启动回调接收该代的上下文。用 `Close` 停止准入，超时后可再次调用等待同一次排空。回调必须实际退出才能释放资源。

3. 配对命令和投影，访问模式为 `deployment`，重试窗口为 1 秒至 30 天。用 `host.Decode` 严格校验 JSON，规范默认值并解析准确目标。计划阶段可经 `Lookup` 读取该所有者的投影。返回可确定判断缺失或版本的证据。计划不能更改原目标或丢弃约束读取。

4. 可信仓储使用占位符绑定参数。每次 `Scan` 执行一个 SELECT，每次 `Exec` 执行一个 INSERT、UPDATE 或 DELETE。在所有者 SQL 内校验目标和 CAS。回调不能延长事务生存期。可信 Go 模块共享进程和数据库，表归属需要代码审查。绝不能接收请求提供的 SQL。

5. 重试沿用操作号和输入，查询回执时使用原目标。从 `*fons.Error` 读取重试指令。提交未决时排空并重开原槽位，随后核查回执。不可重新生成缺失的窗口。输入和结果上限为 64 KiB。每个 Host 最多同时接收 32 次调用，期限为 3 秒，超限明确拒绝。

## 模块工作与停机

每个模块代次支持最多 32 个并发 `Scope.Go` 任务和累计 128 个 `Scope.OnClose` 登记。名称限 1～127 个 UTF-8 字节，不含 NUL。检查每次登记的返回值，登记失败时由调用方释放对应资源。任务返回后释放并发名额。

任务可以正常完成。除停机取消之外的失败会使这个 Host 停止接收新调用并终止其 Web 流。`Close` 仍会等待登记过的工作返回并报告失败，隐藏任务的原始错误。排空后重开 Host。这些限制只覆盖已登记的工作，原生代码需要受信任。

## 离线升级

停止旧进程。保留不可变的旧可执行文件和一致的已关闭数据库，包括可能仍存在的 WAL。原件保持离线。只操作独立副本。把 `Revision` 增加一，`UpgradeFrom` 由 `sha256:` 和旧程序摘要组成。保持模块、依赖、命令、投影和窗口声明不变，仅追加所有者迁移。发生变化的所有者必须全部处于原结构或全部处于完整的新结构，混合状态会被拒绝。启用 Web 时必须提供准确的当前激活修订号，Host 会在迁移前和激活时分别核对。中断可能留下新结构和旧选择。用同一候选程序和原摘要重开该副本。若选择已推进，重开时省略原摘要。切流前验证数据和回执。失败后放弃候选副本，重启完好的原程序和原库。离线副本不能恢复切流后产生的新写入。

笔记应用[第一版](https://github.com/molicherry/Fons/tree/4eb31799c42c0c9d3fee3567f5981db8b0cddfc5/examples/notebook)保存记录，[第二版](https://github.com/molicherry/Fons/tree/fb0f0cd04a5cb40487ca2fe545e236ee9f498100/examples/notebook)增加字节数虚拟列及覆盖索引。第三版保留字节数并删除额外索引。`(item, revision)` 主键已支持查询指定条目的最新记录。释放的页面可复用，文件大小可能不变。第四版只变更程序，不增加迁移。按 1 → 2 → 3 → 4 顺序升级。[实测第三版](f3-attached.zh-CN.md#external-app)与应用 3 使用当前 SDK 重建后的摘要不同。同修订重建不能替换已选程序。每一步保留停机副本和对应程序，在新副本上用下一版程序传入 `-upgrade-from sha256:<旧程序摘要>`。

## 选择展示层

当前协议为 `go/preview.2`，`host.Open` 仍接受 `go/preview.1` 客户端。应用使用可选的[回环处理器](../sdk/host/web.go)时加 `-tags=fons_web`。应用调用 `Open` 且不配置 Web 时不创建 Web 注册表、会话或监听。可执行文件摘要是选中版本的一部分，不同程序使用独立槽位。已启用 Web 的部署重启或回退时还需保留匹配的 `.web` 目录、运行时摘要、插件摘要和激活修订号。

先在 `127.0.0.1` 绑定私有监听地址。调用 `host.OpenWeb` 时传入实际地址、命令 ID、一个槽位、插件 ID、不可变制品摘要和当前激活修订号。首次为 0，每次变更后即使复用同一制品也要提供最新修订号。调用方在发布时提供制品目录，重启时可省略。返回的 `Web` 实现 `http.Handler` 并提供命令配对的查询。停机时停止接入，关闭流和服务器，然后关闭 Host。参照[笔记应用适配器](../examples/notebook/browser.go)限制连接数并设置 HTTP 期限。

仅在可信适配器中调用 `Issue` 和 `Revoke`。从本地认证推导用户名和角色。笔记应用从 `NOTEBOOK_WEB` 读取私有 JSON 配置，`session` 签发短期浏览器凭据，`revoke` 接受已认证编辑者提供的 `session_id`。Web 请求校验该凭据并采用相同的应用授权规则。变更本地策略时还应撤销对应的 Web 会话。严禁将令牌放入 URL 或日志。参见 [CLI 和真实浏览器联测](../tests/f3/notebook_checks.py)。
