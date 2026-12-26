# 运行可选 F2 工作区

[English](f2-workspace.md) | 简体中文

本示例把文本转为大写后保存，用两个独立 React 插件显示变更，还可把事件送到主库中的消费者。[Web SDK](web-v1.zh-CN.md) 说明扩展契约。[原生验收](f2-acceptance.zh-CN.md) 记录复测方法和适用边界。

迁移工作区或服务前，请先阅读[协同备份、隔离恢复与回退](f3-recovery.zh-CN.md)。

## 选择可执行程序

| 从仓库根目录用 Go 1.26.0 构建 | 范围 |
| --- | --- |
| `go build ./cmd/fons` | 默认 [F1](f1-headless.zh-CN.md) 本地 SQLite |
| `go build -tags fons_wasm ./cmd/fons` | [F2a 处理器](f2a-processors.zh-CN.md)，含[备份与回退](f2a-recovery.zh-CN.md) |
| `go build -tags fons_web ./cmd/fons-workspace` | F2b Web 与 SQLite |
| `go build -tags fons_data ./cmd/fons-workspace` | F2c 无界面程序与可选服务 |
| `go build -tags 'fons_data fons_web' ./cmd/fons-workspace` | 同一工作区的 Web 和数据能力 |
| `go build -tags 'fons_data fons_web fons_recovery' ./cmd/fons-recovery` | 独立的[离线恢复](f3-recovery.zh-CN.md)工具 |
| `go build -tags 'fons_data fons_web fons_service' ./cmd/fons-service` | 可选的 Windows SCM 入口 |

每个工作区使用新的私有目录。数据库、workspace.json、web 目录和所有已配置存储作为一个整体管理。F2a 恢复工具只识别其 SQLite 和处理器清单，禁止用于工作区。工作区使用内置转换器，不加载 Wasm。编译了 Web 也要配置运行时才会监听。本机按需分别开启命名源、事件、任务、缓存和事实。

## 启动双插件示例

在 Linux amd64 的同一个 Bash 终端里顺序运行以下片段。构建使用 Node 24 和各项目独立的锁文件。每个新制品有自己的摘要目录。宿主复制并检查这些目录，运行期间无需 Node 服务。Windows 下使用同样的标准输入 JSON、原生 .exe 和命名管道，目录应由本机账号 ACL 保护。

```bash
set -e
umask 077
root=$(mktemp -d)
bin="$root/fons-workspace"
go build -tags 'fons_data fons_web' -o "$bin" ./cmd/fons-workspace
for project in web examples/web/editor examples/web/inspector
do
  (cd "$project" && npm ci --ignore-scripts --no-audit --no-fund && npm run build)
done

node -e '
  const runtime = require("./web/dist/pin.json")
  console.log(JSON.stringify({app_id:"studio",primary:"sqlite",events:true,tasks:true,
    runtime_dir:runtime.path,runtime_release:runtime.release}))
' | "$bin" init -root "$root/data"

call_workspace() {
  local input=${2:-'{}'}
  printf '%s\n' "$input" | "$bin" call -root "$root/data" "$1"
}
"$bin" serve -root "$root/data" > "$root/status.json" &
host_pid=$!
for attempt in {1..100}
do
  if [ -s "$root/status.json" ]; then break; fi
  kill -0 "$host_pid"
  sleep 0.1
done
call_workspace status
```

接下来安装并启用编辑器和检查器。只安装可信发布者的制品。本地示例使用自己构建的摘要。部署其他人提供的制品时，应通过独立认证的渠道获取可信摘要。

```bash
change_ui() {
  local request
  request=$(node -e '
    const [action, name, rev, op] = process.argv.slice(1)
    const pin = require("./examples/web/"+name+"/dist/pin.json")
    console.log(JSON.stringify({action, operation_id:op, plugin_id:"fons-example."+name,
      release:pin.release, expected_revision:rev,
      ...(action==="install" ? {path:pin.path} : {})}))
  ' "$@")
  call_workspace web.change "$request"
}
for plugin in editor inspector
do
  change_ui install "$plugin" 0 "install.$plugin.1"
  change_ui activate "$plugin" 0 "activate.$plugin.1"
done
call_workspace web.status
call_workspace web.issue '{"subject":"alice","role":"editor"}'
```

打开 `status` 返回的完整 `web` 地址，在登录表单中输入令牌。不要把令牌写入 URL、日志或截图。点击**新建记录**，打开 `draft`，输入文字并按 Ctrl+Enter。提交后检查器会更新。单独签发的 `reader` 会话只显示检查器。令牌一小时后过期，宿主退出也会失效。提前撤销时向 `web.revoke` 提交 `session_id`。切换登录 Cookie 会撤销旧会话，其他标签页也会受影响。

## 核对写入和丢失的回复

纯 `fons_web` 程序在 SQLite 记录命令中复用少量预编译 SQL 语句。两个连接池合计最多 4 个连接。读取优先使用 3 个专用连接，也可借用空闲的写入连接。每次请求都要重新绑定参数，按当前授权、所有权和修订号进行检查。无需修改表结构、配置或增加后台进程。重启后所有预编译语句失效。回复丢失时用下文的操作 ID 核对结果。

本机控制通道采用操作系统身份，具有部署管理权限。每次调用接收一个 JSON 对象。相同的命令窗口和回执协议也能在无界面模式使用。每个操作意图生成一个编号，结果确认前保留完整请求。

```bash
window=$(call_workspace record.window)
op=$(node -e '
  const w=JSON.parse(process.argv[1])
  console.log([w.window_epoch,w.now_ms,require("node:crypto").randomBytes(16).toString("hex")].join("."))
' "$window")
body=$(printf '{"operation_id":"%s","input":{"record_id":"check","expected_revision":"0","text":"  alpha  "}}' "$op")
call_workspace record.put "$body"
call_workspace record.put "$body"
call_workspace record.result "{\"operation_id\":\"$op\"}"
call_workspace record.get '{"record_id":"check"}'
call_workspace event.status '{"source_id":"primary"}'
```

两次提交返回相同结果。记录内容为 `ALPHA`，修订号为 `1`。工作区中不存在的记录修订号为 `0`。协议里的十进制修订号和时间戳用字符串表示。重试不能更换输入、窗口或绑定。收到 `COMMIT_UNKNOWN` 后用原操作编号调用 `record.result`。即使已经换源，宿主也按窗口定位原存储。回执缺失、存储离线或结果未确认时继续调查，不自行生成新操作。命令重试窗口为 24 小时，窗口外不保证重放。

## 观察和修复执行

只有本机管理人员能授权示例计数任务。初始授权修订号为 1，默认关闭。以下步骤授权五分钟，提交幂等的加一任务并查询队列。相同的键返回原任务。任务工作器每 250 毫秒轮询一次。示例核实两次提交返回同一任务 ID，最多轮询 50 次，等待任务成功及事件确认。超时后先检查输出的状态再停机。授权仍有效时，排队中的任务可在重启后完成。

```bash
until_ms=$(node -p 'Date.now()+300000')
call_workspace task.grant "{\"expected_revision\":\"1\",\"expires_at_ms\":\"$until_ms\"}"
task=$(call_workspace task.submit '{"idempotency_key":"demo-01"}')
replay=$(call_workspace task.submit '{"idempotency_key":"demo-01"}')
test "$task" = "$replay"

await_example() {
  local attempt row events
  for attempt in {1..50}
  do
    row=$(call_workspace task.get "$task")
    events=$(call_workspace event.status '{"source_id":"primary"}')
    if node -e '
      const task = JSON.parse(process.argv[1])
      const stream = JSON.parse(process.argv[2])
      const delivered = stream.last_sequence !== "0" &&
        stream.acknowledged_sequence === stream.last_sequence
      process.exit(task.state === "succeeded" && delivered ? 0 : 1)
    ' "$row" "$events"
    then
      printf '%s\n' "$row" "$events"
      return 0
    fi
    sleep 0.1
  done
  printf '%s\n' "$row" "$events" >&2
  return 1
}
await_example
call_workspace task.list
call_workspace execution.status
```

撤销时使用最新 `grant_revision`，将 `expires_at_ms` 设为 `"0"`。工作器会重新检查当前授权和处理器身份。先核对任务状态与失败原因，再按任务 ID 调用 `task.cancel` 或 `task.resume`。`task.list` 接受 `after_task_id`，每页最多返回 64 条授权摘要。`task.retire` 接收 `task_ids`，只允许退役已结束至少 24 小时且满足条件的本地任务。显式退役后再次提交相同键可能产生新效果。

每分钟执行的计划可向 `task.schedule` 提交以下对象。停用时携带当前修订号，把 `enabled` 改为 false。每个修订从生效分钟之后开始计算，已有任务保留原身份。

```json
{"schedule_id":"one-minute","expected_revision":"0","expression":"* * * * *","timezone":"UTC","misfire_policy":"bounded-catch-up","catch_up_limit":2,"enabled":true}
```

`cron/v1` 使用五个数字字段和 IANA 2025c。日期和星期不能同时受限。选择 `skip`、`coalesce` 或 `bounded-catch-up`，并提供 1–64 的上限。`task.scan` 接受 `schedule_id`。不存在的本地时间不会触发，重复时刻对应两个 UTC 时间。时钟回拨不能降低已保存的水位。需要外部效果的应用应通过[队列](../internal/modules/tasks)提供经过授权的适配器和结果证据。示例 CLI 不接受任意远程目标。结果未知时停止自动重试，等待核对。

工作区在规划前串行处理同一操作 ID 的请求。不同 ID 可独立执行，维持原有的 128 个并行操作上限。数据源和 Host 准入预算依然生效，取消请求可中止等待。数据库事务独立复核当前修订号、回执和命令窗口。

启用事件后，同一活跃流上的记录命令最多同时借用两条 PostgreSQL 写连接。等待发布许可只占数据源的 32 个排队名额之一，不占常规执行位。写入前仍须取得数据源及 Host 准入。读取、规划、其他更新、投递和 SQLite 写入不经过该限制。取消、绑定失效或先前未核实的提交仍可中止排队命令。

PostgreSQL 业务库确认最初 128 条命令回执后，后续一名写入者可独立采集索引列的统计信息。只针对当前角色拥有、行数估计不为正且较小的回执和发件箱表。每次打开数据源至多尝试一次，上下文限时 200 毫秒，锁等待上限 20 毫秒。采集在业务事务外执行，不能替代所有权检查，不修改服务器设置。应继续执行日常 PostgreSQL 维护。

事件工作器每轮每个来源最多投递 64 条。至少一个来源达到 64 条且整轮成功后，立即重查全部就绪来源。空闲时维持 250 毫秒轮询，错误后等 250 毫秒再试。不会提前认领下一轮的事件。

记录、回执、流序号和发件箱在业务库内一起提交。主库消费者在同一事务提交收件箱和计数器，然后确认原认领。在 `event.status` 比较 `last_sequence` 与 `acknowledged_sequence`。连续失败五次后先修复原因，再把 `failed_event_id` 和 `failed_attempt` 分别作为 `event_id`、`expected_attempt`，连同 `source_id` 提交给 `event.resume`。每次显式请求只增加一次认领机会，不跳过失败的首条事件。

向 `event.retire` 提交 `source_id`、唯一的 `operation_id` 和要保留的第一条序号 `new_floor`。保留 24 小时且消费者确认后，每批最多退役 64 条已确认的事件。中断后使用原请求继续。关注事件和任务各 32,768 条的保留上限，以及 4,096 条活动任务上限。容量耗尽时拒绝新工作。

## 切换和退役 Web 制品

在构建 L2 前保存 L1 摘要。升级编辑器时发布新版本，只重建编辑器项目，然后调用 `change_ui install editor 0 install.editor.2` 和 `change_ui activate editor 1 activate.editor.2`。激活使用 `web.status` 中当前选择的修订号，安装始终用零。持有旧绑定的浏览器必须刷新后才能写入。

回退时向 `web.change` 提交 `action=activate`、`plugin_id=fons-example.editor`、仍在保留期内的 L1 `release`、新的 `operation_id` 和当前 `expected_revision`。只有安装携带 `path`。切换选择会保留后续业务记录。`disable` 后选择仍受保护。换下的制品过了 `retained_until_ms` 可用 `retire` 显式退役。`web.gc` 再次检查引用后清理符合条件的目录。今后仍要回退时请另保留可验证副本。

最后运行以下命令正常停机。重启时沿用相同的程序、`-root` 和数据源配置，再签发登录令牌。

```bash
call_workspace stop
wait "$host_pid"
printf 'Workspace retained in %s\n' "$root"
```

## 选用 PostgreSQL 和 Redis

另建无界面实例时使用数据版程序和新目录。向 `init` 提交以下 JSON，沿用上面的本机控制命令。`primary` 可选择 `sqlite` 或 `postgres`。同时启用 Web 时再提供 `runtime_dir` 和 `runtime_release`。连接值由宿主环境提供。初始化前准备私有存储和数据库权限。不要就地修改已保存的身份或功能开关。

```json
{"app_id":"studio","primary":"postgres","sources":true,"events":true,"tasks":true,"cache":true,"facts":true}
```

| 环境变量 | 含义与用途 |
| --- | --- |
| `FONS_PRIMARY` | PostgreSQL 主库在初始化和每次启动使用的 URL。准备专用的空 UTF-8 数据库并提供迁移权限。适配器要求 PostgreSQL ≥ 16，实测 17.12。 |
| `FONS_SOURCE_RECORDS` | 另一个 PostgreSQL 数据库的 URL。每个身份使用独立目标。宿主启动前提供变量，注册信息中只保存引用名称。 |
| `FONS_CACHE` | 可丢弃的独立 Redis 8 主节点，DB 0。设置有限的 maxmemory、`allkeys-lru` 和 `appendonly no`。 |
| `FONS_FACTS` | 单独的 Redis 8 主节点，DB 0。初始为空。设置 `appendonly yes`、`appendfsync always`、`no-appendfsync-on-rewrite no`、`aof-load-truncated no` 和 `maxmemory-policy noeviction`。 |

使用隔离的套接字，或经过身份认证和证书校验的连接。Redis 接受不带查询选项的 `unix://`、`redis://` 和 `rediss://` 地址。适配器通过 INFO 和 CONFIG GET 检查拓扑与必需配置。开放写入期间固定管理配置。不使用副本或自动故障转移。独立验收套件使用临时数据库，禁止连接生产库。

依次把下列两个对象传给 `source.register` 和 `source.rebind`，每步用 `source.status` 核实。切换改变后续操作的执行位置，不复制记录。另一个模块 `example.reference/display` 在单独改绑前仍指向主库。用 `source.reference` 和记录 ID 查询它的只读展示内容。

```json
{"operation_id":"register.records","source_id":"store","connection_ref":"FONS_SOURCE_RECORDS"}
```

```json
{"operation_id":"bind.records","owner_id":"example.transform","binding_id":"records","source_id":"store","expected_revision":"1"}
```

附加源失联后先恢复连通性，向 `source.refresh` 提交 `source_id`。核实原存储身份和新代次。切回 `primary` 需要新的操作编号和当前修订号。主库丢锁时停止旧宿主并完成核对后再接管。新所有者必须取得主库锁，分别推进主库和目标库屏障。陌生谱系会被阻断。工作区不提供通用跨库事务。限制见[版本化预算](../tests/f2/budget.json)。

`cache.get` 接收 `record_id`，用于允许最多 30 秒陈旧的展示。缺失或 Redis 故障时回源 SQL。代次、修订号和删除标记检查防止延迟回填。业务判断、授权、命令回执和受保护的浏览器查询使用权威数据库。

SQL 提交后，可选缓存工作使用 25 毫秒上下文预算。写入不排队等待缓存建连。写入可以更新已有投影或撤销未完成的回填。无需回填时，内置记录所有者在修订号为 1 时跳过脚本，同一代次内没有更早的正修订号。展示未命中时可以重建字段。每个代次开始时允许无竞争写入尝试一次预热。之后需有明确的展示请求才能再次预热，连续多次请求也只保留一次机会。重建时先预留字段再回读 SQL，重放回执同样遵守此规则。每个代次最多 4,096 个字段。`cached: false` 表示返回 SQL 值。不要因为缓存不可用而重新提交已成功的命令。

缓存每次建立物理连接，包括重连和扩容，都先检查服务角色、拓扑、内存策略、AOF 模式和事实数据集是否存在，再允许访问投影。保持连接存续期间的管理配置与服务端点稳定。首次探测沿用 `EXISTS` 权限。缓存故障时仍禁止把事实服务当作缓存。

首次连接由一个调用方探测，建连预算为 200 毫秒。连接池建好后，可选查询的上下文预算为 75 毫秒。缓存传输错误发生后，同一代次的后续展示请求在 1 秒内直接读取 SQL，之后再探测缓存。条件更新仍然可用。普通未命中仍可触发回填。SQL 查询和回填沿用各自时限。这些预算不限定整条请求的耗时。

带 `fons_data` 的独立工作区、恢复和 Windows 服务程序在各自进程中关闭 go-redis 诊断，将标准错误流留给命令错误。使用公开错误、`cached` 标记及服务端监控判断可用性。[Redis 适配器](notes/implemented/architecture/2026-12-24-offline-storage-errors.zh-CN.md)在拨号错误进入日志之前移除端点信息。打开或关闭适配器不会替换调用方应用的日志器。

### Redis 事实维护

1. 停止所有旧写入者，核实 Redis 配置并调用 `facts.status` 与 `facts.inspect`。记录 SQL 预留的 `storage_identity` 和观察到的 `previous_writer`。只有未初始化的空存储允许原写入者为空。
2. 写入者已断开时，对每笔未决操作向 `facts.review` 传递 `previous_writer` 和 `operation_id`。只读检查验证所有权历史和回执摘要。核对键、修订号和原始值。仅凭缺少回执无法断定中断的请求有没有执行。所有待核对效果都经操作员确认后才能开放写入。
3. 完成这两步后才可向 `facts.open` 提交 `storage_identity`、`previous_writer`、`writers_stopped=true` 和 `reconciled=true`。该操作核对并轮换写入令牌。丢失回复需要重新检查。宿主不会自动开放事实写入。
4. `facts.put` 接受以下对象。`facts.get` 接收 `key`。在写入者已连接时，`facts.receipt` 接收 `operation_id`。重试使用相同意图。回复未知时阻止其他写入。用 `facts.close` 关闭。Redis 重启后原句柄失效，需要重新进入维护窗口。

```json
{"operation_id":"op.a","key":"fact","expected_revision":"0","value":{"name":"oak"}}
```

此受限配置允许 4,096 个对象，单个 JSON 输入最多 4 KiB，永久保留的回执最多 32,768 条，不自动清理。启用前规划容量。Linux 进程中止后在同一磁盘完整重放 AOF，已确认写入丢失零条。要把完整组合恢复到全新目标，请使用[离线流程](f3-recovery.zh-CN.md)。目前证据未覆盖宿主断电、介质损坏和集群故障转移。维护权限和备份应独立于运行中的宿主。

<a id="shutdown"></a>

## 停机与恢复核对

本机 `stop`、Linux SIGTERM、Ctrl+C 或 Windows 服务停止会关闭请求准入及调度。Host 在同一五秒期限内排空本机请求、HTTP 和后台工作，核对主库、关闭连接池后才释放实例锁，未读完的请求会被中断。本机 `stop` 回复表示已接收请求。备份或接管前，等待进程或 SCM 停止并检查退出状态。

写入无法确认或超过期限时，继续隔离其他写入者。被阻塞的驱动可能一直持锁到调用返回或进程结束。第一次未解决的停机可能在 `workspace.json` 旁生成 `shutdown.pending.json`，记录原因、代际、时间和 `primary_commit_confirmed=false`。只要文件仍在或无法检查，下次 `status` 就会返回 `shutdown_diagnostic=true`。磁盘故障也可能导致提示无法落盘。

保留原始文件。恢复前核对权威存储身份和所有者、命令回执、任务尝试、事件确认及独立目标。用原操作 ID 查询。完成对账后将诊断文件归档，以便后续异常记录自己的证据。不能用文件缺失证明已提交，也禁止删除持有中的锁文件。

## 可选 Windows 服务

仅 Windows 上提供 `fons-service`，使用同一工作区，构建需 `fons_service` 加上 `fons_data`、`fons_web` 或两者。构建不会安装服务。使用本地 NTFS 私有目录以及具备服务登录权的专用低权限账户。对独立保护的可执行文件仅授予读取和执行权限，写权限限于自身状态目录。注册前以该账户运行 `fons-workspace init`，本机管理调用也使用该身份。所需连接变量由部署环境提供，服务命令行中不得包含密钥。

SCM 的二进制路径可按下例设置。注册名必须与 `-name` 相同。服务使用规范化的绝对根目录及回环地址。Web 工作区选择固定的可用端口。

```text
"C:\Fons\bin\fons-service.exe" -name FonsWorkspace -root "C:\Fons\state" -listen 127.0.0.1:8173
```

通过 SCM 启动和停止已注册服务。主库就绪后才报告运行。Windows 报 1066 时查看服务专用退出码。10–12 表示访问受限、文件缺失或就绪信息无效。20–29 涵盖配置、所有权、迁移、监听、制品及其他工作区错误。30–32 分别指停机超时、结果未确认和诊断写入失败。40 代表数据库驱动错误，1 代表未分类。不会向 SCM 传递原始报错或凭据。

正常停机后以部署账户执行[离线流程](f3-recovery.zh-CN.md)。通过 `-host` 提供服务原程序，保留原始文件以便回退。离线工具会创建独立根目录，不会注册、启动或重新配置服务。

Web 发布要求当前用户 SID 与目录所有者匹配，受保护的目录 ACL 只含该用户和 SYSTEM。对其他账户创建的制品树追加服务 SID 会违反部署约定。不要递归更改此 ACL。[原生测试](../internal/workspace/service_windows_test.go)只在一次性运行器上使用 LocalService。在共享机器上，其他 LocalService 服务具有相同的用户身份，会共用管理信任边界。
