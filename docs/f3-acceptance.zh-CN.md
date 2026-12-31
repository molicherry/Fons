# F3 amd64 原生恢复与资源验收

[English](f3-acceptance.md) | 简体中文

[`fea5bee` 的 amd64 结果](f3-preview.zh-CN.md)涵盖 Linux 上的 E01～E08、三组 HTTP 对照、SQLite 读取、恢复和两项原生 Windows 作业。在该修订运行[独立应用检查](#application-run)。较早的对照见 [`68dabfc`](f3-attached.zh-CN.md)。[原 SDK 实测](f3-application.zh-CN.md)见 `386a352`。[`6d5ddb2`](f3-stability.zh-CN.md#integrated)包括[持续 Web 写入](f3-web-writes.zh-CN.md)和[原独立应用缺口](f3-stability.zh-CN.md#external-evidence)。`86c8014` 见[早期 Linux 结果](f3-stability.zh-CN.md#results)。每组归档都使用匹配的源码与复核脚本。

[实测结果](#results)包括 Linux 和 Windows Server 2022 amd64 上的默认 Host、处理器和工作区。Linux 还对三级流水线和两种工作区配置分别进行了 30 分钟活动和 30 分钟空闲测试。前期超时与带采样的诊断复测在下文单独列出。

实际维护请按[离线操作指南](f3-recovery.zh-CN.md)执行。以下测试创建一次性数据库、服务与私有目录，切勿接入生产部署。四平台发行门槛、物理断电验收和 Fons 自身发行许可仍未闭合。

## 在 Linux 上复现

使用干净的完整 Git 检出、Go 1.26.0、Node 24 和 Python 3.11 或 3.12。按 [F2 原生前置条件](f2-acceptance.zh-CN.md#native-setup)准备 `FONS_TEST_PG`、`FONS_TEST_REDIS_SERVER` 和 `FONS_F2_BROWSER`，使用 PostgreSQL 17.12、Redis 8.0.2 与 Chromium 154。同一机器一次只运行一套验收。计时负载使用未启用竞态检测的程序。输出写在源码树外。

```bash
set -euo pipefail
export GOMAXPROCS=4 GOTOOLCHAIN=local
out="$(mktemp -d)"
mkdir "$out/old"
git archive 71cac1ecdb11ae846a94fd0aa662e20a4c44b551 | tar -x -C "$out/old"
(cd "$out/old" && go build -tags fons_wasm -trimpath -buildvcs=false \
  -ldflags="-s -w" -o "$out/prior" ./cmd/fons)
npm run verify:f1 -- --out "$out/f1"
npm run verify:f2a -- --budget-runs 3 --out "$out/f2a" --previous "$out/prior" \
  --previous-pin sha256:7e8edfa9a77e5dcb77dfef6a00cf6b2105a0f5f9912cae63f9197148c799200b
npm run verify:f3:processors -- --f2a "$out/f2a" --out "$out/processors.json"
npm run verify:f2 -- --out "$out/f2"
npm run verify:f3 -- --f2 "$out/f2" --out "$out/f3"
npm run verify:licenses -- --notices "$out/notices"
```

长测沿用同一检出和已通过的对应前置报告，保留构建好的 Web 制品。三组负载及等长空闲窗口合计三小时，另需准备、清理和验证时间。

```bash
npm run verify:f3:processors -- --extended --f2a "$out/f2a" --out "$out/processors-extended.json"
npm run verify:f3 -- --extended --f2 "$out/f2" --out "$out/f3-extended"
```

## Windows Server 2022

[处理器工作流](../.github/workflows/f2a-processors.yml)运行默认原生客户端、`f6bcafa` 的 Windows 处理器旧版、命名管道、两个 NTFS 卷和临时低权限账户测试。[工作区工作流](../.github/workflows/f2-workspace.yml)启动私有 PostgreSQL，在同一 Windows 运行器上使用 Chrome 和临时服务。控制端可读取公开清单，服务身份拥有私有 Web 文件、恢复集和还原状态。Windows 只跑短测。工作区流程先缓存已锁定的 Go 下载，使用与 Linux 相同的 E01 私有文件代理、独立笔记应用和模块校验和。构建无界面和 Web 两种配置，并在隔离 Web 构建中运行四个原有应用检查。复核器对照原生 Windows 可执行文件与 Linux 交叉构建的摘要。该外部应用的完整 E02 负载、升级序列和浏览器交接另在 Linux 运行。Redis 进程和 Linux 信号用例在 Linux 单独执行。

Windows F2a 和 A12 处理器验收通过 `--runner-data` 在 `RUNNER_TEMP` 下创建全新 Host 目录。该目录须位于检出目录外，所属本地固定 NTFS 卷必须与系统卷独立。两阶段必须使用一致的选项，无回退逻辑。本地未指定时仍使用默认临时目录。保留两个卷的 ACL 和跨卷用例。[存储对照](../tests/f2a/volumes.py)放在原生测量之后，不能替代原测量结果。见[适用条件与失败记录](f3-application.zh-CN.md#systems)。 本轮结果见[Windows 原生报告](f3-preview.zh-CN.md#systems)。

Windows 工作区任务也向 `verify:f3:windows` 传入 `--runner-data`。仅为 SQLite 和 PostgreSQL 两个生命周期测试进程在独立 NTFS 运行器卷分配新的 `TMP` 和 `TEMP` 目录。同一台运行器在两组测试开始前及全部结束后，对每个卷各执行 256 次独立的 4 KiB 写入，每次都同步，结束后按相反顺序测量。结果记录卷角色和耗时。在探测前选定存储，耗时不参与选卷，也不改变 12,016 个初始事件的 120 秒上限。早期工作区记录保留原测试条件。见[失败记录及适用范围](notes/implemented/testing/2026-12-29-windows-workspace-storage.zh-CN.md)。

## 如何解读测量

F2 门槛另以 `-tags fons_web` 运行纯 Web 的 SQLite 测试，Linux 启用竞态检测。单独运行覆盖独立 Web 程序实际使用的命令路径，包括提交前后子进程直接退出。用例还检查 SQLite 页数上限、4 个读取占用连接且第 5 个等待时停机，以及出错后继续读取和恢复写入的能力。Web 与数据组合继续核验自身的存储路径。F3 会检查所存 F2 报告中的命令参数、必测用例与跳过记录。

标准 Linux 运行将[对等客户端](../tests/f3/peer.py)与 [CLI 驱动](../tests/f2a/native.py)导出到固定的默认程序旁。两个进程使用相同应用名和不同槽位。一侧禁用、被终止、重启恢复、重新激活并停止时，另一侧持续服务，随后在原库交换角色。检查文件句柄、控制套接字、模块选择、操作窗口和结果。[E05](acceptance-spec.zh-CN.md#external)还使用[笔记应用](go-preview.zh-CN.md)及独立凭据验证进程和内嵌 Host 两种情形。

[HTTP 中断演练](../tests/f2/http_restart_linux_test.go)使用 F2 的纯 Web 与完整程序，驱动开启竞态检测。覆盖纯 Web 加 SQLite、SQLite 控制库加 PostgreSQL 业务库和 PostgreSQL 主库。两种数据组合均使用分开的 Redis 服务。每种组合以 32 并发在看到 1、8、16 个成功响应头后分别强制退出，共 3 次。客户端丢弃响应体，重启后查询额外提交。先核对所有权，通过鉴权按原操作查询得到 `NOT_FOUND` 并用独立 SQL 连接核对，才能重发。最终停机后每库核验 97 份结果及回执，含中断前已确认的 1 笔写入。故障演练与全部计时负载分开运行。

[工作区验收器](../scripts/verify-f3.py)重建 `9b9991a` 的完整 Host，并与 [F2 归档摘要](evidence/f2/amd64-20261223/index.json)比对。两种主库均要求隔离恢复后拒绝旧写入与不兼容程序。新副本应推进至修订 2，开放流量前启动原部署应仍为修订 1。验收器按 [backup/v1](contracts/backup-v1.schema.json)检查全部公开清单。

[工作区预算](../tests/f3/budget.json)覆盖两种配置。一种使用 SQLite 控制库和 PostgreSQL 业务库，另一种由 PostgreSQL 兼任两者。Linux 还启用独立的缓存与事实 Redis 进程。初始 10,000 次写入走 HTTP。每轮预热 32 次后测量 192 次，1、8、32 并发各重复三轮。驱动和 Host 处于同一原生 Go 测试进程，常驻内存和句柄含驱动。磁盘统计包含工作区、Redis 目录与数据库大小，排除集群级 WAL。

排空初始事件后，每两秒建立会话，写入八条记录、停用并重新激活编辑器、回收制品及提交任务。Linux 还核对 Redis 重复写入和缓存。仅清理保留窗口使用推进的测试时钟。受保护的写入、事件和任务必须各保留一个。随后进入等长空闲期，再独立核对离线快照。[原 F2 工作负载](../tests/f2/budget.json)单独测量独立 Host。

[请求计时](../internal/workspace/request_clock_test.go)使用 Linux 单调时钟 `time.Since` 或 Windows `QueryPerformanceCounter`，分别测量每次 HTTP 写入和整个批次。报告记录时钟来源及每秒计数，用于时间换算，实际测量精度仍受运行环境影响。间隔无效或换算后为零微秒时判定失败。执行时限仍由原时钟控制。

`cycle_us` 数组从 `tick.1` 开始，每个两秒周期一行，保存本轮八次写入按升序排列的耗时，单位为微秒。每行的 p95 和 p99 都等于最大值。[独立工作线程检查](../internal/workspace/worker_transactions_test.go)在数据库调用边界统计次数，排除驱动的采样查询。物理磁盘操作需要另外测量。

[处理器测试](../tests/f3/processors.py)使用独立单帧客户端及[处理器预算](../tests/f3/processors.json)。每种组合离线预置 10,000 条记录，同步成批写入 1 KiB，核对 64 KiB 与 1 MiB 的拒绝行为。32 并发时只有首次成功计入吞吐量，明确限流单独计时。确认被拒请求没有回执和记录，以相同意图重试一次，再核对重启后的最终效果。三级流水线每 15 秒停用一个提供者、确认调用受阻、激活新一代并以 8 并发写入 64 条记录。资源样本覆盖 Host 与私有目录。激活、停机和空闲趋势分别检查。

每次核对都在同一只读事务中扫描两张 SQLite 表。检查全部预置数据，每个预期操作必须对应一条记录和一份回执，同时核实应用、命令、作用域、目标和返回值。重放及重启前后重复核对。八组内存反例包括两条记录共用一份回执、另一份回执孤立的情况。Host CPU 计数覆盖每组首次请求及驱动线程的创建和退出，回复时间记录最慢同步批次内各次完成的偏移量，均不含重试。

<a id="sustained-web"></a>

### 复核持续 Web 写入

完成 Linux 原生 F2 验收后，让 `$out` 指向空的外部目录，`$f2` 指向包含 `report.json` 的目录。使用有完整历史的干净检出，保留 F2 生成的运行时和插件文件。两次运行使用同一 Go 工具链、模块缓存和存储。

```bash
python3 -B tests/f3/compare_web.py --f2 "$f2" --calibration --out "$out/web-series-calibration.json"
python3 -B tests/f3/compare_web.py --f2 "$f2" --out "$out/web-series.json"
python3 -B tests/f3/compare_web.py --f2 "$f2" --out "$out/web-series-2.json"
python3 -B tests/f3/compare_web.py --f2 "$f2" --out "$out/web-series-3.json"
```

这项 Linux 专项检查重新构建 `ea8577e` 和候选版的纯 Web Host。两个可执行文件的摘要须分别匹配历史对照和原生运行。客户端沿用 Web 测试驱动。先单独校准一对，再串行运行 3 组，每组按均衡顺序运行 12 对正式样本。每个全新 Host 有 10,000 条起始记录，只预热一批 32 次，随后以 32 并发通过 HTTP 连续写入 96 批，每批 192 次。每条输入 1 KiB。所有批次沿用原 F2 上限。客户端逐条检查响应，最终快照中所有 18,464 条新增记录都要匹配回执。计时结束后退出进程、离线核对。中断的序列视为不完整，保留原文件，复测使用新的输出路径。

## 单独对比有序投递成本

使用同一套 Linux 临时 PostgreSQL 集群，在其他计时测试之外运行投递基准。每个样本重建 PostgreSQL 发件箱，使用真实 SQLite 收件箱和业务效果。统计来源提交次数，核对全部已提交效果并按正反两种顺序比较。速率排除预置和工作线程轮询，不代表 Web 响应延迟。

```bash
for variant in separate combined combined separate; do
  go test -tags fons_data -count=1 -run '^$' \
    -bench "^BenchmarkEventDrain$/^${variant}$" -benchtime=2048x \
    -timeout=5m ./internal/modules/events
done
```

<a id="results"></a>

## 2026 年 12 月 24 日实测结果

[证据索引](evidence/f3/amd64-20261224/index.json)将报告绑定到 [`b9aefc4`](https://github.com/molicherry/Fons/commit/b9aefc483c2044b6fbf8737c47b256f02125cbb9)。[Linux](evidence/f3/amd64-20261224/linux) 和 [Windows](evidence/f3/amd64-20261224/windows) 目录保存报告和公开清单。Windows 原生运行分别为[处理器 51554740713](https://github.com/molicherry/Fons/actions/runs/51554740713) 和[工作区 51554740544](https://github.com/molicherry/Fons/actions/runs/51554740544)。每列均含本套件的子测试。浏览器列还包含环境和契约测试。各套件有重叠，不宜相加。

| amd64 | F1 | F2a | F2 单元 | F2 浏览器 | F3 维护 | F3 命令行 |
| --- | --- | --- | --- | --- | --- | --- |
| Linux | 306 | 439 | 117 | 8 | 197 | 4 |
| Windows | 289 | 426 | 110 | 8 | 189 | 3 |

另一次 [Linux 组合竞态检查](evidence/f3/amd64-20261224/diagnostics/linux-combined-race.json)使用 `go test -race -p 1 -count=1`，启用 `fons_data,fons_web,fons_wasm,fons_recovery,fons_service` 标签，24 个包的 740 项测试通过（含子测试）。真实进程用例的程序摘要与原生报告一致。计时用例 `TestNativeSmoke` 和 `TestNativeLifecycle` 按上文流程单独运行，不启用竞态检测。Windows 服务代码仍需在 Windows 上执行。

### 默认体积与兼容性

| amd64 | 默认包数 | 默认程序 B | Web 与数据 B | 恢复工具 B | 服务程序 B |
| --- | --- | --- | --- | --- | --- |
| Linux | 151 | 8,122,633 | 18,649,353 | 17,367,305 | — |
| Windows | 168 | 7,785,472 | 18,952,192 | 17,586,688 | 18,929,664 |

Go 1.26.0 使用 `-trimpath -buildvcs=false -ldflags="-s -w"`。两平台的默认程序和包清单均与 [F2 基线](f2-acceptance.zh-CN.md)逐字节一致。恢复命令、SCM 服务、Web 界面、附加存储和 Wasm 引擎仍按需选择。[声明索引](evidence/f3/amd64-20261224/notices-index.json)覆盖 16 个 Go 组合和 3 个 Web 项目。[许可核查](third-party.zh-CN.md)复现了相同的 41 份声明文件。Fons 自身发行许可仍待决定。

[Linux F1 负载](evidence/f3/amd64-20261224/linux/f1-metrics.json)测得 p95 为 25.27 毫秒，p99 为 29.35 毫秒，每秒写入 655.60 次。另用同一默认程序与原 Go 客户端重复 7 轮，每轮以 8 并发写入 1 KiB，正式计时 200 次。[`default_go_client.runs`](evidence/f3/amd64-20261224/linux/f2a.json) 中，p95 为 8.54 至 54.26 毫秒，p99 为 11.43 至 303.13 毫秒。7 个 p95 和 7 个 p99 的中位数分别为 21.14 和 25.06 毫秒。错误为零，常驻内存峰值不超过 18,988 KiB。各轮均符合原 250 和 1,000 毫秒上限，规划容量时仍需考虑同一程序的运行波动。

F2a 的 [Linux](evidence/f3/amd64-20261224/linux/f2a.json) 和 [Windows](evidence/f3/amd64-20261224/windows/f2a.json) 运行使用相同的 `processor/v1` 模式、三个插件发布摘要和一致性向量。两平台均接受 18 份有效报文、拒绝 15 份无效报文，并验证旧 Host 升级、重放和回退。

每个 F2a 组合全新启动三次，每次 8 并发，预热 10 次，测量 200 条命令。下表及后续表格中的 p95 和 p99 分别取各轮最高值，单位为毫秒，向上保留两位小数。两者可能来自不同轮次。最低速率向下保留两位小数。

| amd64 | 内置 | 一个提供者 | 三个提供者 |
| --- | --- | --- | --- |
| Linux | 58.46 / 163.35 | 126.30 / 142.00 | 95.38 / 136.36 |
| Windows | 116.64 / 130.15 | 107.52 / 127.80 | 188.59 / 211.37 |

### 持续处理器负载

系统名后为活动、空闲两个阶段各自的分钟数。每个并发档包含 576 次正式测量请求。32 并发时，首次成功与重试数之和为 576。最后一列为该并发档最慢一轮每秒首次成功数。1 和 8 并发限值为 250 / 1,000 毫秒。32 并发时成功与明确拒绝分别受 1,000 / 3,000 毫秒限值约束。最低成功速率为每秒 20 次。

| 系统 · 分钟 | 组合 | 1 | 8 | 32 | 32 首次成功 / 重试 | 32 最低每秒 |
| --- | --- | --- | --- | --- | --- | --- |
| Linux 3 | builtin | 14.59 / 26.64 | 29.06 / 38.87 | 112.95 / 126.01 | 576 / 0 | 494.27 |
| Linux 3 | single | 31.09 / 73.56 | 50.58 / 80.29 | 98.10 / 120.91 | 245 / 331 | 189.02 |
| Linux 3 | pipeline | 53.93 / 143.41 | 71.32 / 108.10 | 190.68 / 208.15 | 219 / 357 | 69.50 |
| Windows 3 | builtin | 17.85 / 66.55 | 81.66 / 129.25 | 295.46 / 330.10 | 576 / 0 | 117.22 |
| Windows 3 | single | 20.20 / 62.05 | 125.74 / 161.89 | 476.93 / 525.33 | 574 / 2 | 69.75 |
| Windows 3 | pipeline | 30.10 / 63.06 | 142.76 / 182.17 | 814.66 / 853.78 | 576 / 0 | 40.64 |
| Linux 30 | builtin | 10.71 / 19.01 | 19.53 / 23.96 | 112.69 / 131.89 | 576 / 0 | 523.76 |
| Linux 30 | single | 14.13 / 33.65 | 28.86 / 33.69 | 48.02 / 51.30 | 254 / 322 | 304.69 |
| Linux 30 | pipeline | 29.04 / 62.17 | 61.11 / 67.14 | 70.19 / 83.04 | 223 / 353 | 178.18 |

两个平台正式测量的拒绝原因均为 `plugin.resource-limit`。逐条确认被拒操作未写记录或回执，随后均用原标识重试一次成功。32 并发的延迟列只统计成功请求。短测中，三级流水线在 Linux 上首次接受 576 次请求中的 219 次，在 Windows 上首次接受全部 576 次。Windows 单阶段组合拒绝了两次。准入率受运行环境影响。

下表为三级流水线结果。每次重新激活必须创建新一代，并在 12 秒内完成。延迟统计每次激活后以 8 并发提交的 64 次写入。激活时间、常驻内存高水位和句柄采样均取最大值。意图数为重启后复核的操作标识总数，含预热和重放探针。

| 系统 · 分钟 | 轮次 | 代数 | 激活毫秒 | p95 / p99 毫秒 | 峰值 MiB | 句柄 | 意图数 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Linux 3 | 12 | 13 | 2285.31 | 158.68 / 165.48 | 166.21 | 16 | 2785 |
| Windows 3 | 12 | 13 | 1402.50 | 148.43 / 226.15 | 166.87 | 171 | 2785 |
| Linux 30 | 120 | 121 | 2595.03 | 226.75 / 321.74 | 164.79 | 16 | 9697 |

[Linux 加长运行](evidence/f3/amd64-20261224/linux/processors-extended.json)复核 10,000 条预置记录、9,697 条新增记录和一一对应的 9,697 份回执。空闲 30 分钟期间，常驻内存从 132,036 KiB 降至 93,020 KiB。起止两次磁盘占用均为 63,587,100 字节，打开句柄均为 16 个。验收器也检查中间样本并重新计算增长斜率。

### 工作区负载与恢复

[F2 独立程序五种负载](evidence/f3/amd64-20261224/linux/f2.json)各提交 2,016 次写入（含预热），停机后工作线程均为零。最高实测 p95 和 p99 分别为 601.44 和 751.03 毫秒。下表为 F3 两套 SQL 配置下的 HTTP 写入。排空列测量初始 12,016 条事件的处理时间，限值为 120,000 毫秒。记录与任务总数在停机后核实，事件效果数等于记录数。

| 系统 · 分钟 | SQL | p95 / p99 毫秒 | 排空毫秒 | 轮次 | 记录 / 任务 | 清理毫秒 | 停机毫秒 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Linux 3 | SQLite + PG | 170.47 / 229.18 | 14762 | 90 | 12737 / 91 | 5279 | 90 |
| Linux 3 | PG | 174.40 / 241.24 | 49044 | 90 | 12737 / 91 | 5227 | 11 |
| Windows 3 | SQLite + PG | 169.15 / 225.52 | 89790 | 90 | 12737 / 91 | 12868 | 140 |
| Windows 3 | PG | 226.82 / 291.51 | 63642 | 90 | 12737 / 91 | 4764 | 11 |
| Linux 30 | SQLite + PG | 150.88 / 186.88 | 19089 | 900 | 19217 / 901 | 10366 | 53 |
| Linux 30 | PG | 234.26 / 296.67 | 68359 | 900 | 19217 / 901 | 8414 | 15 |

上表每行统计九组各 192 次的请求。下表只统计排空后每轮八次的周期写入。汇总百分位数覆盖所有周期写入，每轮的上限仍独立生效，单次慢请求也可能导致该轮失败。最后两列为活动及空闲期的常驻内存高水位与采样计数峰值。PG 连接数排除采样连接。

| 系统 · 分钟 | SQL | 全部周期 p95 / p99 毫秒 | 最慢轮次 | 最大毫秒 | 峰值 MiB | 句柄 / 协程 / PG 连接 |
| --- | --- | --- | --- | --- | --- | --- |
| Linux 3 | SQLite + PG | 106.52 / 152.68 | 70 | 196.20 | 41.35 | 33 / 9 / 8 |
| Linux 3 | PG | 71.65 / 110.14 | 68 | 156.86 | 33.86 | 25 / 9 / 9 |
| Windows 3 | SQLite + PG | 40.21 / 46.98 | 15 | 58.36 | 39.15 | 195 / 9 / 8 |
| Windows 3 | PG | 50.72 / 53.47 | 4 | 57.28 | 33.49 | 174 / 9 / 9 |
| Linux 30 | SQLite + PG | 105.95 / 181.35 | 422 | 442.07 | 39.38 | 33 / 11 / 8 |
| Linux 30 | PG | 112.57 / 193.99 | 356 | 756.32 | 34.07 | 25 / 9 / 9 |

[Linux 加长运行](evidence/f3/amd64-20261224/linux/f3-extended.json)中，每套配置每阶段采集 181 个样本。按 SQLite + PG、PG 的顺序，空闲常驻内存斜率分别为每分钟 −0.116 和 −0.089 MiB，句柄数分别保持在 33 和 25。与活动期首个样本相比，两组磁盘占用最大增量均小于 38 MiB。每组清理 19,216 条事件和 900 个任务，保留保护窗口内的事件、任务和回执各一条。所有配置停机后工作线程、流和会话均为零。PG 组合的单库连接数曾达到允许的 9 个，部署时需复核连接池容量。

队列测试先占满每源 16 个执行位和 32 个等待位，再占满 Host 的 64 个执行位和 64 个等待位。超额请求明确拒绝，取消一半排队请求后成功补满空位。最慢回收用时在 Linux 上为 1,976 微秒，Windows 上为 577 微秒。每层各重复 3 次，均无残留请求。

[Linux](evidence/f3/amd64-20261224/linux/f3.json) 在两个会话受阻时收到 SIGTERM，9 毫秒内停机。重启后读到修订 1，重放推进至修订 2，任务效果仅一次。[Windows](evidence/f3/amd64-20261224/windows/f3.json) 的 LocalService 用例在 SQLite 有写锁竞争时耗时 151 毫秒，无竞争时耗时 29 毫秒，两次均带有未完成的 HTTP 请求。控制端无法读取私有文件。恢复拒绝前台 Host，使用[固定服务程序的恢复集](evidence/f3/amd64-20261224/windows/manifest-service.json)还原了修订 1。

两平台均拒绝不兼容的 Host 和旧写入。原部署保留修订 1，隔离副本推进至修订 2。三个备份中断点均未留下清单，六个恢复中断点均未留下可启动目标。隔离清除只移除了两条示例记录，共三个修订。源部署和普通恢复副本均保留两条记录，无关计数器仍为 1。

### Linux 子进程文件大小限制

复现[手工检查](evidence/f3/amd64-20261224/diagnostics/linux-file-limit.json)时，在临时本地 SQLite 工作区运行实测的 Web 与数据 Host。复用同一操作 ID，对键 `check` 提交两次 `record.put`，文本为带首尾空格的 `alpha`，预期修订 `0`。停止 Host 后按[隔离流程](f3-recovery.zh-CN.md)操作。只对两次故意触发写入失败的命令加上 `prlimit --fsize=65536:65536 --` 前缀。每一步使用独立操作 ID，除明确检查复用外使用新目标。

1. 限制 `backup`，检查未出现 `manifest.json`。另行正常备份。使用正常备份的可信摘要验证残缺目录被拒、完好备份通过。
2. 限制从完好备份集到新目录的 `restore`。检查暂存的意图标记存在且没有 `workspace.json`，启动失败，以正常限额重新向已占用目录恢复也应被拒绝。
3. 重新验证完好备份集并恢复到另一空目录。比较操作前后的备份集文件摘要。保持隔离，分别启动恢复副本和原部署，读取记录及原回执。

数据库为 126,976 字节，加密快照为 127,004 字节。两次受限写入均返回 `INTERNAL`。残缺备份集返回 `NOT_READY`，复用已占用的恢复目录返回 `CONFLICT`。两个有效部署都返回修订 1 的 `ALPHA`。备份集和父进程限制保持不变。这项检查只覆盖单文件超限，物理介质故障、整个文件系统空间耗尽和断电仍待验证。

## 如何复核一次运行

请使用包含实测提交及各旧版基线的完整克隆。请在隔离环境安装[锁定的 Python 依赖](../prototypes/f0/requirements.txt)，从仓库根目录执行。如果当前代码已经更新，请另行检出实测版本，传入证据目录的绝对路径。命令只需 Git 对象和归档 JSON，无需数据库、浏览器或备份密钥。

```bash
python3 -B scripts/review-f3.py --test-rejections docs/evidence/f3/amd64-20261224
```

本次复核验证了索引中的 51 份文件，并拒绝全部 22 份改坏的副本。[复核程序](../scripts/review-f3.py)检查文件清单、Git 输入、程序摘要、测试结果及负载门槛，重新计算斜率并在内存中改动样本做反向验证。索引用于检查混入其他版本和复制缺失，需单独确认索引来源。归档中的备份材料仅有公开清单，描述的是临时测试数据，无法用于恢复部署。

| 核查问题 | 复现入口 | 报告字段 |
| --- | --- | --- |
| A10-06 发送确认丢失会重复产生效果吗？ | [有序投递和进程中断](../internal/modules/events/handoff_test.go) | `maintenance.observations` |
| A11-01 迁移中断后保留什么？ | [SQLite](../internal/storage/sqlite/migration_cut_test.go)、[PostgreSQL](../internal/storage/postgres/migration_cut_test.go)、[仅测试用的非事务检查点](../internal/storage/postgres/migration_step_test.go) | `maintenance.passed` |
| A11-02 清除范围是否限于新副本中指定的所有者？ | [清除和依赖约束](../internal/workspace/recovery_purge_test.go) | `maintenance.observations` |
| A11-03/04 不完整恢复集能否就绪？ | [进程中断](../internal/workspace/recovery_faults_test.go)、[外部回执](../internal/workspace/recovery_external_test.go)、[PostgreSQL 后端退出](../internal/workspace/recovery_backend_test.go)、[新旧 Host](../tests/f3/upgrade_test.go) | `maintenance`、`upgrade`、`manifest-*.json` |
| A12-02 停机时是否会与其他写入者重叠？ | [排空屏障](../internal/workspace/stop_test.go)、[SIGTERM](../tests/f3/signal_linux_test.go)、[SCM](../internal/workspace/service_windows_test.go) | `maintenance`、`shutdown` |
| A12-03/04 队列和空闲期增长有界吗？ | [压力](../internal/core/pressure_test.go)、[工作区](../internal/workspace/endurance_test.go)、[处理器](../tests/f3/processors.py) | `pressure`、`lifecycles`、处理器 `profiles` |

## 失败记录与修正

[运行索引](evidence/f3/amd64-20261224/index.json)记录了 Git 提交、任务 ID、原报告摘要以及 GitHub 制品摘要。[诊断目录](evidence/f3/amd64-20261224/diagnostics)保留失败报告和部分日志。GitHub 的日志和压缩包可能到期。复测通过后依旧保留前次失败。

- Linux `84cb777` 的 [SQLite 本地预热](evidence/f3/amd64-20261224/diagnostics/linux-84cb777-load.json)在 8 并发第二轮超出预算。p95 和 p99 分别为 1,938.16 和 2,040.09 毫秒，错误数为零。用相同代码、预算和程序单独复测，分别为 85.61 和 137.47 毫秒。首次运行与其他套件重叠，波动的具体原因尚未确认。

- Windows [51484393420](https://github.com/molicherry/Fons/actions/runs/51484393420) 和 [51485872582](https://github.com/molicherry/Fons/actions/runs/51485872582) 分别报告服务退出码 `1066/1` 和 `1066/29`。私有 Web 目录要求匹配所有者。测试改用 LocalService 准备和核对状态，确认控制端无法读取私有文件。ACL 策略保持不变。[51488017783](https://github.com/molicherry/Fons/actions/runs/51488017783) 已通过。

- Windows [51491665491](https://github.com/molicherry/Fons/actions/runs/51491665491) 使用 Python 3.12 的 `monotonic()` 计时，内置处理器短请求的中位数为零，验收器拒绝了该结果。驱动改用 `perf_counter()` 并核对分辨率，保留正时长要求。

- Windows [51491665342](https://github.com/molicherry/Fons/actions/runs/51491665342) 使用 SQLite 和 PostgreSQL 时，在 120 秒排空期限内完成 12,016 次效果中的 11,980 次，工作线程错误为零。现在确认目标提交后，在同一来源事务内确认前一项并最多领取一项。来源提交成功后才能继续发送，结果不确定时仍按正常领取和收件箱检查恢复。

- [Linux 首次运行 `fed97d4`](evidence/f3/amd64-20261224/diagnostics/linux-fed97d4-processors.json) 在第二次重新激活后超出原有的 250 毫秒 p95 上限。8 并发的 64 次写入均成功。激活耗时 2.09 秒，写入组 p95 为 307.49 毫秒，p99 为 317.09 毫秒。该次未采集分组 CPU 计数。

在[同提交复测](evidence/f3/amd64-20261224/diagnostics/linux-fed97d4-repeat-processors.json)中，12 轮全部通过，第二轮 p95 为 73.32 毫秒，最高为 163.26 毫秒。复测区间内 Linux CPU 配额限流累计次数始终为 6,144。首次运行没有对应的计数区间。这组对照使用修正前的回执检查。

复查中还发现了独立的验收逻辑缺陷。使用 10,000 条预置记录和 65 次真实写入的对照中，让两条记录引用同一次操作后仍能统计出 65 条匹配。修正后拒绝了改动行，测试事务回滚后原有映射通过。核对改成每张表只扫描一次，消除按应用重复查找的开销。核对在请求计时区间之外执行，这项对照不能确定前次延迟超标的原因。

- `c88ae3d` 的 [Linux 工作区首次长测](evidence/f3/amd64-20261224/diagnostics/linux-c88ae3d-extended.json)在 SQLite 控制库和 PostgreSQL 业务库组合下完成 620 轮。[`tick.621`](evidence/f3/amd64-20261224/diagnostics/linux-c88ae3d-extended-sqlite-extended-partial.json) 的 8 次请求全部成功。中位数为 1,125.411 毫秒，p95 和 p99 均为 1,191.510 毫秒。每组只有 8 个样本，这两个百分位数都取最大值。p95 超出 1,000 毫秒上限，驱动停止，尚未执行 PostgreSQL 主库场景。

- [带采样复测](evidence/f3/amd64-20261224/diagnostics/linux-c88ae3d-repeat-extended.json)的第一种配置完成了 900 轮以及 30 分钟空闲和恢复检查。PostgreSQL 主库在 [`tick.383`](evidence/f3/amd64-20261224/diagnostics/linux-c88ae3d-repeat-extended-postgres-extended-partial.json) 停止，8 次写入全部成功，中位数为 1,095.026 毫秒，最大值为 1,138.574 毫秒。最后一组完整的十秒采样覆盖到第 380 轮。

[外部计数](evidence/f3/amd64-20261224/diagnostics/linux-c88ae3d-repeat-extended-counters.json)通过独立只读管理会话采样。第二次失败前五秒内，单行聚合的 25 个样本全部读到，出现 `WalSync`、`WALWrite`、事务锁和行锁等待。cgroup 未触发限流。虚拟机记录到 106 次设备刷盘，累计 1,142 毫秒。原多行读取器在 50 次 PostgreSQL 采样中漏读 16 次并重新连接。状态持续时间无法衡量单次等待，虚拟机计数还包含其他负载，观察器本身也有开销。两次超时的原因均未确定。

[关闭外部采样的对照](evidence/f3/amd64-20261224/diagnostics/linux-c88ae3d-clean-extended.json)使用同一提交、程序、负载和预算，两套配置各通过 900 轮。各自核实 19,217 条记录、等量事件效果和 901 次任务效果，清理分别耗时 6,662 和 9,138 毫秒。更新后代码的正式测试单独执行。

[旧版对照](evidence/f3/amd64-20261224/diagnostics/worker-control.json)在 `c88ae3d` 上只叠加 `source_sha256` 列出的两个 Go 测试文件。用 Go 的 `-overlay` 把旧版全新检出目录中的文件绝对路径映射到实测提交的对应文件绝对路径。在 SQLite 和 PostgreSQL 上，32 轮空轮询均进入 96 次写事务、32 次读事务，每次事件发布经过 6 条仓储 SQL。新版[工作线程测试](../internal/workspace/worker_transactions_test.go)在空闲单源上测得零写事务、64 次读事务。[分配测试](../internal/modules/events/allocation_test.go)测得 4 条 SQL，回滚后已提交序号仍然连续。这些计数可以验证数据库操作减少，无法预测下一次存储停顿。

- `3bd56ed` 的 [Windows 运行 51550155205](https://github.com/molicherry/Fons/actions/runs/51550155205) 通过服务、升级和第一套 90 轮 Go 测试。[请求原始样本](evidence/f3/amd64-20261224/diagnostics/windows-51550155205-lifecycle-sqlite.json)中 720 个读数有一个为零，驱动拒绝了第 4 组。Windows 上的 Go 运行时使用系统中断时间，短请求可能落在同一个时钟刻度内。更新后的负载驱动使用 `QueryPerformanceCounter` 并记录频率，继续拒绝零耗时和倒退值。

- `b9aefc4` 的 [Linux 处理器首轮](evidence/f3/amd64-20261224/diagnostics/linux-b9aefc4-processors.json)在 `pipeline/c1-r3-warm` 停止。32 次写入均成功，用时 1.603149 秒，每秒 19.9607 次，未达到每秒 20 次的门槛。p95 为 76.96 毫秒，p99 为 84.92 毫秒。此前两组正式测量分别为每秒 42.39 和 24.22 次。失败组的 Host 用户态和内核态 CPU 时间增量分别为 1,470 和 180 毫秒，仅凭这些计数无法确定原因。

[完整短测复测](evidence/f3/amd64-20261224/linux/processors.json)使用相同提交、程序、制品和预算。对应组每秒完成 32.92 次，随后 192 次正式写入每秒完成 34.17 次。12 轮重新激活后的最高 p95 为 158.68 毫秒。流水线重启后，10,000 条预置记录未变，2,785 条新增记录和 2,785 份回执一一匹配。独立加长测试的对应预热组和随后 192 次写入分别为每秒 52.53 和 49.42 次。评估部署容量时仍需考虑首次未达标的情况。

Linux [有序投递基准](evidence/f3/amd64-20261224/diagnostics/event-drain.json)每次均核实 2,048 次效果。分开执行时来源提交 4,096 次，每秒 83.58 和 110.1 条。合并后来源提交 2,080 次，每秒 275.9 和 209.1 条。[连接池对照](notes/implemented/architecture/2026-12-24-event-drain.zh-CN.md)单独测量有界 pgx 缓存。这两组对照仅描述实测环境。

## 结果适用范围

证据只覆盖实测的 amd64 系统、程序、服务版本、输入规模和时段。Windows 使用私有 PostgreSQL 实例。Redis 进程和加长负载仅在 Linux 执行。高负载下队列可能满载，请求仍可能被明确拒绝。评估容量和部署时需要考虑已记录的尾延迟超标。

进程中断及文件大小限制测试无法覆盖全部物理故障。外部写入者须持续隔离，未决效果须独立核对。ARM64 原生验收仍按[实施计划](implementation-plan.zh-CN.md)暂缓，四平台发行门槛尚未满足。[发布计划](design.zh-CN.md)还要求单独决定许可和分发方式。

<a id="application-run"></a>

## 独立应用和并发写入

沿用运行标准命令的干净 Linux amd64 检出、`FONS_F2_BROWSER` 指定的本机 Chromium、F2 制品和输出目录。保留 `4eb3179`、`fb0f0cd`、`68dabfc` 及实测修订的 Git 历史，并在 Go 缓存中备好锁定的第三方依赖。四版独立应用与两份 SDK 导出组成八个组合。E08 另行重建 `3p`，逐项核对应用 3 在 `68dabfc` 实测的无界面可执行文件、SDK 和锁文件，用于验证已有安装的升级与回退。用当前 SDK 重建同一份源码（`32`）会改变摘要。SDK 2 使用实测提交。[构建检查](../tests/f3/review_notebook.py)仅在使用相同前缀时完整导出归档逐字节相同的情况下沿用 `fb0f0cd`，并为四版调用方核验归档及模块校验和。依次执行以下命令。将 `vda` 换成临时数据库所在 Linux 整块设备名。观察器只读取计数，不写设备。

```bash
python3 -B tests/f3/test_repeat_notebook.py
npm run verify:f3:application -- --out "$out/application.json"
python3 -B tests/f3/review_notebook.py --report "$out/application.json" --native "$out"
python3 -B tests/f3/compare_web.py --f2 "$out/f2" --attached-baseline --calibration --out "$out/web-calibration.json"
for i in 1 2
do
  python3 -B tests/f3/compare_web.py --f2 "$out/f2" --attached-baseline --out "$out/web-series-$i.json"
done
python3 -B tests/f3/compare_workspace.py --recovery vda --out "$out/http.json"
python3 -B tests/f3/compare_workspace.py --recovery vda --invert --out "$out/http-inverted.json"
python3 -B tests/f3/summarize_writes.py --native "$out" \
  --web "$out/web-calibration.json" "$out"/web-series-*.json \
  --http "$out/http.json" "$out/http-inverted.json" > "$out/writes.json"
python3 -B tests/f3/repeat_notebook.py --application "$out/application.json" --out "$out/application-repeats.json"
python3 -B tests/f3/notebook_phases.py --application "$out/application.json" \
  --repeats "$out/application-repeats.json" --out "$out/application-phases.json"
python3 -B tests/f3/compare_data.py --reads --baseline attached --f2 "$out/f2" --out "$out/web-reads.json"
for baseline in attached recovery application
do
  python3 -B tests/f3/compare_data.py --f2 "$out/f2" --baseline "$baseline" \
    --out "$out/full-http-$baseline.json"
done
python3 -B tests/f3/combined_race.py --native "$out" --out "$out/race"
```

[E01～E08](acceptance-spec.zh-CN.md#external)在仓库外的临时目录运行[笔记应用](go-preview.zh-CN.md)。驱动导出本地 Go 模块代理，核对归档和校验值，移除开发用依赖替换，构建调用方时禁用联网解析。复核只需要汇总观测、公开标识、摘要与计时。驱动不导出临时凭据。Linux 进程计数仅用于本项诊断。Windows 使用导出的独立模块运行内嵌应用冒烟。

负载子进程失败或超时时，保留整个未完成报告。[失败标记](notes/implemented/testing/2026-12-27-consumer-failure.zh-CN.md)记录配对、顺序编号、时间、输出摘要与退出或超时状态。可识别的报错还会列出阶段、负载和轮次。进一步排查前请私下记录摘要。保留原件，用新目标文件从校准起完整复跑。不要拼接报告或公开原始进程输出。参阅[中断对照记录](f3-comparisons.zh-CN.md)。

[E02 复测](../tests/f3/repeat_notebook.py)单独调用已有负载测试。对五种兼容的应用和 SDK 配对各校准一次，再运行 30 种平衡排列。每个配对在各位置各出现六次，也分别紧邻在其余每个配对之前六次。每次使用新进程、新库，逐库检查 5,904 行。统计不计校准轮，原始应用报告单独保留。

[排队诊断](../tests/f3/notebook_phases.py)使用配对 42 的原测试程序和隔离模块缓存中的独立计时版本。先校准一对，再交替测量 12 对。[Linux 组合检查](../tests/f3/combined_race.py)核对五个部署程序，再以竞态检测方式复用现有 Go 用例。原始日志保存在私有目录中，[用例索引](f3-attached.zh-CN.md#external-app)只需其中的 `checked.json`。完整归档可使用[离线复核命令](f3-attached.zh-CN.md#verify-app)。

[完整 HTTP 对照](../tests/f3/compare_data.py)只用 F2 原有 `TestNativeSmoke` 驱动的 `postgres-web` 与 `sqlite-web`。每次锁定未插桩候选及一个基准。`attached` 对应 `68dabfc`，`recovery` 对应 `a828c09`，`application` 对应 `386a352`。保留原预算，等待所有事件和任务排空。每组先校准一次，再按 24 种均衡顺序运行四种组合。三组使用同一个测试客户端并保留原始结果。

[纯 Web 查询对照](../tests/f3/paired_reads.py)复用 `ea8577e` 的历史客户端及两份测试差异。须保留该修订，程序摘要必须与原客户端完全相同。每个进程先运行原有写入，再在 1、8、32 并发下运行纯读和 75% 读、25% 写的混合负载。核对每次响应及最终 3,312 笔回执与记录的关联。汇总排除首对准备检查与每组 64 次预热，随后两轮共 24 对，纳入全部 512 次请求的测量组。

纯 Web 的测量基准为 `68dabfc`，插桩 HTTP 对照仍以 `a828c09` 为基准。纯 Web 序列的估计不计入校准轮，记录每次实测延迟和每 100 毫秒的响应完成量。在各进程内分别合并完整区间后计算吞吐波动。HTTP 诊断在两版程序上用临时探针观测 A12 负载，排空原有事件。结果与未插桩的生命周期测量分别记录。
