# F3 amd64 原生恢复与资源验收

[English](f3-acceptance.md) | 简体中文

实际维护请按[离线操作指南](f3-recovery.zh-CN.md)执行。以下测试创建一次性数据库、服务与私有目录，切勿接入生产部署。四平台发行门槛、物理断电验收和 Fons 自身发行许可仍未闭合。

## 在 Linux 上复现

使用干净的完整 Git 检出、Go 1.26.0、Node 24 和 Python 3.11 或 3.12。按 [F2 原生前置条件](f2-acceptance.zh-CN.md)准备 `FONS_TEST_PG`、`FONS_TEST_REDIS_SERVER` 和 `FONS_F2_BROWSER`，使用 PostgreSQL 17.12、Redis 8.0.2 与 Chromium 154。同一机器一次只运行一套验收。计时负载使用未启用竞态检测的程序。输出写在源码树外。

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

[处理器工作流](../.github/workflows/f2a-processors.yml)运行默认原生客户端、`f6bcafa` 的 Windows 处理器旧版、命名管道、两个 NTFS 卷和临时低权限账户测试。[工作区工作流](../.github/workflows/f2-workspace.yml)启动私有 PostgreSQL，在同一 Windows 运行器上使用 Chrome 和临时服务。控制端可读取公开清单，服务身份拥有私有 Web 文件、恢复集和还原状态。Windows 只跑短测。Redis 进程和 Linux 信号用例在 Linux 单独执行。

## 如何解读测量

[工作区验收器](../scripts/verify-f3.py)重建 `9b9991a` 的完整 Host，并与 [F2 归档摘要](evidence/f2/amd64-20261223/index.json)比对。两种主库均要求隔离恢复后拒绝旧写入与不兼容程序。新副本应推进至修订 2，开放流量前启动原部署应仍为修订 1。验收器按 [backup/v1](contracts/backup-v1.schema.json)检查全部公开清单。

[工作区预算](../tests/f3/budget.json)覆盖两种配置。一种使用 SQLite 控制库和 PostgreSQL 业务库，另一种由 PostgreSQL 兼任两者。Linux 还启用独立的缓存与事实 Redis 进程。初始 10,000 次写入走 HTTP。每轮预热 32 次后测量 192 次，1、8、32 并发各重复三轮。驱动和 Host 处于同一原生 Go 测试进程，常驻内存和句柄含驱动。磁盘统计包含工作区、Redis 目录与数据库大小，排除集群级 WAL。

排空初始事件后，每两秒建立会话，写入八条记录、停用并重新激活编辑器、回收制品及提交任务。Linux 还核对 Redis 重复写入和缓存。仅清理保留窗口使用推进的测试时钟。受保护的写入、事件和任务必须各保留一个。随后进入等长空闲期，再独立核对离线快照。[原 F2 工作负载](../tests/f2/budget.json)单独测量独立 Host。

[请求计时](../internal/workspace/request_clock_test.go)使用 Linux 单调时钟 `time.Since` 或 Windows `QueryPerformanceCounter`，分别测量每次 HTTP 写入和整个批次。报告记录时钟来源及每秒计数，用于时间换算，实际测量精度仍受运行环境影响。间隔无效或换算后为零微秒时判定失败。执行时限仍由原时钟控制。

`cycle_us` 数组从 `tick.1` 开始，每个两秒周期一行，保存本轮八次写入按升序排列的耗时，单位为微秒。每行的 p95 和 p99 都等于最大值。[独立工作线程检查](../internal/workspace/worker_transactions_test.go)在数据库调用边界统计次数，排除驱动的采样查询。物理磁盘操作需要另外测量。

[处理器测试](../tests/f3/processors.py)使用独立单帧客户端及[处理器预算](../tests/f3/processors.json)。每种组合离线预置 10,000 条记录，同步成批写入 1 KiB，核对 64 KiB 与 1 MiB 的拒绝行为。32 并发时只有首次成功计入吞吐量，明确限流单独计时。确认被拒请求没有回执和记录，以相同意图重试一次，再核对重启后的最终效果。三级流水线每 15 秒停用一个提供者、确认调用受阻、激活新一代并以 8 并发写入 64 条记录。资源样本覆盖 Host 与私有目录。激活、停机和空闲趋势分别检查。

每次核对都在同一只读事务中扫描两张 SQLite 表。检查全部预置数据，每个预期操作必须对应一条记录和一份回执，同时核实应用、命令、作用域、目标和返回值。重放及重启前后重复核对。八组内存反例包括两条记录共用一份回执、另一份回执孤立的情况。Host CPU 计数覆盖每组首次请求及驱动线程的创建和退出，回复时间记录最慢同步批次内各次完成的偏移量，均不含重试。

## 单独对比有序投递成本

使用同一套 Linux 临时 PostgreSQL 集群，在其他计时测试之外运行投递基准。每个样本重建 PostgreSQL 发件箱，使用真实 SQLite 收件箱和业务效果。统计来源提交次数，核对全部已提交效果并按正反两种顺序比较。速率排除预置和工作线程轮询，不代表 Web 响应延迟。

```bash
for variant in separate combined combined separate; do
  go test -tags fons_data -count=1 -run '^$' \
    -bench "^BenchmarkEventDrain$/^${variant}$" -benchtime=2048x \
    -timeout=5m ./internal/modules/events
done
```
