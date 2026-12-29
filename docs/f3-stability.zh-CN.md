# F3 amd64 延迟与恢复核验

[English](f3-stability.md) | 简体中文

`386a352` 见 [E01～E08、竞争写入和恢复](f3-application.zh-CN.md)。本页保留 [`6d5ddb2` 实测](#integrated)、[原独立应用缺口](#external-evidence)、[纯 Web 写入](f3-web-writes.zh-CN.md)和 [Windows 状态](#new-windows)。更早的[结果](#results)、[故障检查](#faults)、[延迟比较](f3-latency.zh-CN.md)和[原生报告](f3-acceptance.zh-CN.md#results)仍对应各自修订。

实际恢复请使用[操作手册](f3-recovery.zh-CN.md)。以下实验需要隔离的测试服务，以受控对照和一次性虚拟机故障补充[原生套件](f3-acceptance.zh-CN.md)。默认 Host 不增加依赖包、守护进程或维护端点。沿用原有负载预算、处理器 ABI、Web SDK 锁和同步提交。

## 复现 Linux 对照

在 Linux amd64 上使用含完整历史的干净检出，准备[原生环境](f3-acceptance.zh-CN.md)，完成 F2 构建以生成固定的 Web 制品。对照使用 Go 1.26.0 和 Python 3.12。保留相同的一次性 PostgreSQL 17.12 和 Redis 8.0.2 测试环境。同一台机器一次只跑一项负载，输出放在检出目录以外。

```bash
set -euo pipefail
export GOMAXPROCS=4 GOTOOLCHAIN=local
out="$(mktemp -d)"
mkdir "$out/old"
git archive 3c13bccdaf9a6fa00e0d6ad626894e5a69ee24fa | tar -x -C "$out/old"
(cd "$out/old" && go build -tags fons_wasm -trimpath -buildvcs=false \
  -ldflags="-s -w" -o "$out/prior" ./cmd/fons)
python3 -B tests/f3/compare_processors.py --previous "$out/prior" \
  --out "$out/paired-processors.json"
python3 -B tests/f3/compare_workspace.py --out "$out/paired-http.json"
```

[处理器对照](../tests/f3/compare_processors.py)核实历史二进制及客体摘要。旧版和候选版各运行两次，交换先后顺序。每个 Host 运行三组单客户端预热和测量，另做六轮停用、重新启用与八客户端写入。驱动核对每次效果、对应回执、代际和重启结果。激活耗时不含随后的写入，CPU 为 Host 用户态与内核态时间之和。调用结束即销毁客体实例。

[HTTP 对照](../tests/f3/compare_workspace.py)把两次提交导出到临时目录，通过 Go overlay 注入[仅测试计时](../tests/f3/testdata/phaseprobe.go)。保留原 HTTP 客户端和准入逻辑、10,000 条预填充、两档超限拒绝，以及 1、8、32 客户端各三轮测试。每轮预热 32 次、测量 192 次。阶段计时包含预热，HTTP 分位数不包含。每次运行核实记录、回执、事件、投递、收件箱回执和已确认效果各 12,016 条。此诊断在首次清空积压并有序停止后结束，正式验收另跑短测与长测。

慢样本指至少 10 毫秒的实测区间。操作锁计时包含等待其他请求释放锁的时间，候选版单独计量取得常规执行位前等候两个发布名额之一的时间，事务启动包含借用 PostgreSQL 连接。序号、回执和投递语句计时到驱动返回行句柄为止。提交包含服务端确认。不同请求之间可能重叠，不能直接求和作为总耗时。观测代码和系统环境都会影响速率。

各阶段的 `tails_ms` 按批次记录排在 p95、p99 和最慢位置的请求及其各自的阶段耗时，预热单独列出。`http` 沿用客户端原始计时，`invoke` 为记录命令校验输入之后的内部耗时，其他字段为该命令各类调用耗时之和。`admission` 计量普通数据源和 Host 的准入耗时，`verify` 计量 PostgreSQL 所有权检查，`cache` 包含可能发生的权威读取，与其他字段可能重叠。阶段汇总另含数据库后台工作。仅在请求期间用内存中的摘要关联模拟客户端与服务端命令，返回时清除。[复核器](../tests/f3/review_diagnostics.py)检查计时顺序、覆盖范围以及与每轮实测结果的一致性。

## 复现虚拟机存储故障

使用独立的 Linux amd64 测试账户。[控制程序](../tests/f3/media.py)需要支持 TCG 和 NBD 的 QEMU、SeaBIOS、内建 virtio PCI、ext4、串口控制台、devtmpfs 和 initramfs 的 Linux amd64 内核、对应的 `virtio_blk.ko` 或 `.ko.xz`、静态 BusyBox 和 `mke2fs`。将实际路径填入下列变量。示例使用 Debian 云内核和可信的 Redis 8.0.2 程序。使用动态链接的服务程序时，按运行时名称带入动态加载器及共享库。只对可信程序运行 `ldd`。Host 二进制仅用于核对发布身份，静态链接的客体测试程序执行恢复逻辑。仅在一次性虚拟机中运行该测试程序。

```bash
go build -tags fons_web,fons_data -trimpath -buildvcs=false \
  -ldflags="-s -w" -o "$out/host" ./cmd/fons-workspace
python3 -B tests/f3/media_disk_test.py -v
CGO_ENABLED=0 go test -c -tags fons_data,fons_web,fons_recovery,fons_media \
  -trimpath -buildvcs=false -ldflags="-s -w" -o "$out/probe" ./internal/workspace
redis_args=()
while IFS= read -r lib; do
  redis_args+=(--redis-lib "$lib")
done < <(ldd "$FONS_TEST_REDIS_SERVER" | awk '$3 ~ /^\// {print $3} $1 ~ /^\// {print $1}')
python3 -B tests/f3/media.py --redis "$FONS_TEST_REDIS_SERVER" "${redis_args[@]}" \
  --host "$out/host" --probe "$out/probe" \
  --qemu "$qemu" --firmware "$firmware" --bios "$bios" --kernel "$kernel" \
  --module "$module" --busybox "$busybox" --mke2fs "$mke2fs" \
  --out "$out/linux-media.json"
```

不共享挂载，不接入物理设备，不启用虚拟机网络接口。每个场景从同一份已验证快照开始。[专用测试盘](../tests/f3/media_disk.py)大小为 64 MiB，通过私有 Unix 套接字提供。关机后只保留已刷新或强制持久化的写入。每次突然停机之前都会向独立文件发出一次对齐的直接写入，不做同步。重启后必须读到原始字节。可信摘要由独立控制程序保存。禁止为此测试填满共享文件系统或中断生产系统。

[设备单测](../tests/f3/media_disk_test.py)将刷新排在对照写入之后。未指定停点时，这次刷新会持久化对照块。指定停点时，设备确认本轮对齐的 4 KiB 对照写入一次，随即暂停处理请求，直至虚拟机退出。之后的刷新无法完成。下一次启动检查 4 KiB 仍全为零。强制持久化写入不能触发停点。`fons.media/v2` 和 `fons.media-postgres/v3` 报告中的停点写入和刷新计数必须与设备最终计数相同。

每次执行应使用新的 `--out` 路径。`--case` 单例仅供排查。执行矩阵期间，客体启动或校验失败时，控制端会保存已完成项目、未完成步骤及已取得的设备计数。保留该文件。复核要求每组镜像完成全部用例。

[事实测试](../internal/workspace/recovery_fact_media_linux_test.go)在在线确认、恢复事实提交和最终发布后中断 SQL 与 Redis。另一个场景在恢复事实时拒绝设备写入。Redis 使用私有 Unix 套接字、不淘汰、同步 AOF 和禁止载入截断日志的配置。一次重启特意使用截短的目标日志副本，原始日志在此期间保持离线。每个服务使用独立目录。切换写入者前先复核操作回执。成功恢复仍然只代表原备份时点。

[虚拟机测试](../internal/workspace/recovery_media_linux_test.go)还验证暂存及最终发布时实际耗尽文件系统空间和设备拒绝写入。重启后核对原始记录、全新恢复结果、拒绝复用已有目标以及完整副本核验。实测只覆盖一种虚拟存储模型。物理掉电、设备固件、Windows 设备故障、部署环境的外部效果核对以及暂缓的 ARM64 目标仍需单独验证。

## 复现 PostgreSQL 崩溃恢复

以非 root 的 Linux amd64 账户运行，准备 Go 竞态检测所需的 C 工具链。将 `FONS_TEST_POSTGRES_BIN` 指向包含 `initdb` 和 `postgres` 的可信 PostgreSQL 17.12 目录。使用固定的 Redis 8.0.2 和上方构建的工作区 Host。临时目录路径应足够短，以便创建 Unix 套接字。

```bash
export FONS_TEST_POSTGRES_BIN FONS_TEST_REDIS_SERVER
python3 -B tests/f3/restart.py --host "$out/host" --out "$out/linux-cluster.json"
```

[驱动](../tests/f3/restart.py)执行两轮[隔离测试](../internal/workspace/recovery_cluster_linux_test.go)。每轮创建一个全新的 PostgreSQL 子进程，关闭 TCP 监听，不接受外部服务地址或数据目录。每次中断只通过进程句柄操作该子进程。测试等待完全退出，并核实服务器的立即停机消息和重启时的自动 WAL 恢复。启动工作区前，分别查询两个 SQL 库。私有 Redis 事实服务在 PostgreSQL 重启期间保持运行。此处内核和文件系统仍在运行。

## 如何解读专项试验

32 并发名额试验在 `1478e69` 上使用 HTTP 探针。预填充、超限拒绝、1 和 8 并发组保持不变。只有 32 并发组重复 12 次，每个进程共核实 14,032 次效果。SQLite 控制库按 2、3、3、2 个名额依次测量，PostgreSQL 控制库按 3、2、2、3 个名额测量。`reserved` 为持有发布许可的耗时。`held` 从序号查询返回行句柄开始，计至提交结束，可能包含驱动解码和等待提交响应的时间。

事件投递试验在 `1478e69` 和临时构建上使用同一组 12,016 次 HTTP 写入。临时构建同时改变三处行为。整轮成功且用满配额时可立即再跑一轮，PostgreSQL 可同时确认投递并推进水位，收件箱处理下一条连续事件时省去一次多余查询。SQLite 同时沿用现有写入占位。开始下一轮前须查看所有就绪来源。试验测量这些变更的合计效果。该负载不会触发重复事件的流或序号冲突，另以恢复测试验证此分支。

## 证据范围

默认[复核](../scripts/review-f3.py)要求 Linux 和 Windows 原生结果来自同一候选提交。只有单独标记 `incomplete` 的 `fons.f3-linux-diagnostics/v1` 索引才适用 `--linux-diagnostics`。该模式会核对 Linux 短测、长测和专项诊断，明确列出 Windows 待执行项，并拒绝完整索引。默认复核拒绝诊断索引。交叉构建和历史原生结果仅作补充。

## 复现加长 HTTP 对照

沿用 HTTP 对照的输入。逐条执行以下命令。最后两项需要 Linux cgroup v2 CPU 控制器以及和父进程共享的单调时钟。发布试验要选择临时 PostgreSQL 实例所在整块设备的内核名称。控制器只读取 sysfs 中的设备计数器。

```bash
python3 -B tests/f3/compare_workspace.py --longer --out "$out/http-repetitions.json"
python3 -B tests/f3/compare_workspace.py --cache concurrent --out "$out/cache-trial.json"
python3 -B tests/f3/compare_workspace.py --cache display --out "$out/cache-demand.json"
python3 -B tests/f3/compare_workspace.py --cache first --out "$out/cache-first.json"
python3 -B tests/f3/compare_workspace.py --publication "$device" --out "$out/publication-trial.json"
```

每个进程用 1 个客户端测 3 批，用 8 个和 32 个客户端各测 24 批，每批仍预热 32 次、正式测量 192 次。加上初始的 10,000 次写入，每个进程在停止前核对 21,424 项效果。PostgreSQL 控制库按前版、候选、候选、前版执行。SQLite 控制库从另一侧开始。两者的业务写入都使用 PostgreSQL。保留失败及已完成的对照。每份加长报告保存实测速率和分位数，含预热的阶段汇总，以及各阶段最高实测 p99 对应的同一条命令。精简文件前核对所有排名样本。

第一条命令比较两个完整版本。其余对照从同一个 Git 树导出，只在候选侧替换指定生产文件。[复核器](../tests/f3/review_diagnostics.py)锁定这些文件，[驱动](../tests/f3/compare_workspace.py)核对预算、依赖锁和 Web 摘要。复测的分位数可能不同。复核器按已存对照实际使用的版本和输入检查。

[时钟插桩](../tests/f3/testdata/wake.go)记录至少 10 毫秒的阶段区间，整个命令和发布排队记录至少 100 毫秒的区间。[父进程](../tests/f3/wake.py)请求每 2 毫秒唤醒一次，记录至少 10 毫秒的空档，每隔至少 20 毫秒核对 CPU 限流计数，并在 Go 测量开始和结束时对齐 Linux 单调时钟。时钟夹测跨度和漂移都须在 1 毫秒以内。区间覆盖预热及排空。一个进程未唤醒不能证明所有进程都已停顿。

[发布插桩](../tests/f3/testdata/order.go)记录回执插入成功和流序号递增成功的顺序。从读出所分配的序号起，分别测到开始提交和驱动收到提交回复。后者包含服务器可能已释放锁之后的调度和驱动开销。观察进程以至少 10 毫秒的间隔读取设备统计，保留写入累计耗时增加至少 20 毫秒或刷盘累计耗时增加至少 10 毫秒的区间。累计计数可能包括并行操作和无关流量，无法定位某次写入属于哪个应用。

Go 返回非零退出码时，如果所选路径可写，生成独立的 `fons.interrupted-http/v1` 报告，含完成的轮次及可取得的失败测量。复测使用新路径。复核器会拒绝将中断数据计为通过。

## 复现 PostgreSQL 与 Redis 同时中断

使用首次虚拟机试验中相同的 Host、探针、Redis、内核和 QEMU 文件。以无特权 Linux 用户执行，`FONS_TEST_POSTGRES_BIN` 指向独立重启测试使用的 PostgreSQL 17.12 服务端目录。[PostgreSQL 测试环境](../tests/f3/media_pg.py)采用 Debian 的 PostgreSQL 17 布局、该目录中的 `pg_config` 及系统 UTC 时区数据。虚拟机中以新建的启用校验和的集群的无特权所有者运行服务端。本机信任仅限这个关闭网络监听的私有测试实例。使用可信的二进制和运行库。

```bash
fons_libraries() {
  ldd "$1" | awk '$3 ~ /^\// {print $3} $1 ~ /^\// {print $1}' | LC_ALL=C sort -u
}
pg_args=(--postgres-bin "$FONS_TEST_POSTGRES_BIN")
while IFS= read -r lib; do
  pg_args+=(--postgres-lib "$lib")
done < <(LC_ALL=C comm -23 <(fons_libraries "$FONS_TEST_POSTGRES_BIN/postgres") \
  <(fons_libraries "$FONS_TEST_REDIS_SERVER"))
python3 -B tests/f3/media.py --redis "$FONS_TEST_REDIS_SERVER" "${redis_args[@]}" \
  "${pg_args[@]}" --host "$out/host" --probe "$out/probe" \
  --qemu "$qemu" --firmware "$firmware" --bios "$bios" --kernel "$kernel" \
  --module "$module" --busybox "$busybox" --mke2fs "$mke2fs" \
  --out "$out/linux-postgres-media.json"
```

[第二组虚拟机](../internal/workspace/recovery_postgres_media_linux_test.go)使用新的 384 MiB ext4 测试盘与 768 MiB 客户机内存。每次中断前另行提交一条 WAL 对照记录，重启必须恢复该行、回放 WAL 并核对业务记录及其操作回执。源、部分完成的目标与全新重试分别使用独立数据库对和事实服务。事实使用同步 AOF。重试必须在全新存储上恢复并通过核验，新事实写入方仍未接管。由控制器独立保留清单摘要。

每个数据库分别进行 2 次拒写试验。`pg-precheck/extra` 与 `pg-precheck/primary` 通过独立对照表上的新写入，让服务器在检查保留会话前停机。重启后该写入必须不存在。`pg-rotated` 和 `pg-commit/extra` 的设备拒写分别等到对应会话检查成功后才启用。`fons.media-postgres/v3` 报告将每项失败关联到目标、阶段、公开错误码、原因和重试策略。附加库提交后硬关机与随后主库提交报错会留下相同的持久化 SQL 行，两者的诊断不同。

## 在 Linux 检查 Windows 编译

Windows 作业待执行时，将上一次成功的 Windows `f2a.json`、`f2.json` 和 `f3.json` 放在同一目录，单独运行[编译检查](../tests/f3/windows_build.py)，与计时测试错开。使用 Linux amd64 的 Go 1.26.0 和被测提交的干净检出。脚本面向 Windows amd64，设定 `CGO_ENABLED=1`，检查没有包需要 C 编译器。它检查 PE 文件头并清除临时可执行文件，不执行 Windows 代码。服务、ACL、恢复和延迟仍需要 Server 2022 作业验证。

```sh
python3 -B tests/f3/windows_build.py --reference "$PREVIOUS_WINDOWS" --out "$OUT/windows-cross.json"
```

## 单独测量 PostgreSQL 所有权查询

使用干净的 `7bfc51f` 源码树及其副本，副本中仅将 [PostgreSQL 存储](../internal/storage/postgres/store.go)换成候选版。锁连接、`pg_locks` 条件和超时保持一致。容量为正时仅预处理这一条语句。在候选版检出目录下，使用原生 PostgreSQL 夹具运行 `go test -race -count=10 -tags fons_data -run '^TestKeeperProbePlan$' ./internal/storage/postgres` 单独验证。启用预处理时，服务端报告的该语句执行次数须等于实际发起的探测数。零容量时保留直接执行。

复用 [compare_workspace.py](../tests/f3/compare_workspace.py) 中加长 HTTP 发布负载和独立[时钟、设备观测](../tests/f3/wake.py)。仅执行 PostgreSQL 配置，先按 `previous, candidate, candidate, previous` 顺序，再交换版本。每个进程须核实 21,424 次效果。在读取探测计数前开始额外计时，到取得许可时记为 `keeper_wait`，真正执行的 `QueryRow` 和 `Scan` 合计耗时记为 `keeper_io`。释放许可后再提交这两个时长。两者均包含在 `verify` 内，计算其他阶段合计时须避免重复。报告标识了源码变更和测试计时。只运行在可信检出中审阅过的代码。离线复核器仅把报告值当作数据读取。

<a id="integrated"></a>

## 2026 年 12 月 26 日 `6d5ddb2` 的 Linux amd64 实测

同一版本通过 Linux 原生短测和长测。[Windows 作业](#new-windows)未能启动，[证据索引](evidence/f3/amd64-recovery-20261226/index.json)仍为 `incomplete`。[独立应用核验](#external-evidence)覆盖部分建议项，单独记录。

可按问题查阅[中断请求](#new-storage)、[工作区长测](#new-cycles)、[处理器流水线](#new-processor)、[离线恢复](#new-recovery)和[延迟对比](f3-latency.zh-CN.md#new-http)。新增 36 对纯 Web 持续负载的吞吐均提高，[合并 p99 下降，批速率变异系数升高](f3-web-writes.zh-CN.md#web-client)。默认程序逐字节一致，单独计时。

| 检查 | 通过数（含子测试） | 范围 |
| --- | --- | --- |
| [F1](evidence/f3/amd64-recovery-20261226/linux/f1.json) | 306 | 默认无界面 Host |
| [F2a](evidence/f3/amd64-recovery-20261226/linux/f2a.json) | 443 | 处理器、授权、升级与回退 |
| [F2](evidence/f3/amd64-recovery-20261226/linux/f2.json) | 183 / 23 / 8 / 4 | 单元、纯 Web 写入、浏览器、SDK |
| [F3](evidence/f3/amd64-recovery-20261226/linux/f3.json) | 295 / 4 / 4 | 维护、命令行、HTTP 中断。双 Host 另见 `peer`。 |
| [组合竞态检查](evidence/f3/amd64-recovery-20261226/diagnostics/linux-combined-race.json) | 881 | 24 个包，零跳过。原生短测和生命周期计时另跑。 |

表中测试有重叠，不能相加。[依赖清单](evidence/f3/amd64-recovery-20261226/notices-index.json)与原先 16 种 Go 配置和 3 个 Web 工程一致。F2a 和 F2 预算、Web SDK 锁与 3 个 Web 制品均匹配 `86c8014`。

在含此报告的检出目录复核 123 个索引文件时，保留[上一版对照索引](evidence/f3/amd64-stability-20261225/index.json)与 Git 历史。复核器检查摘要和指定断言，拒绝篡改的输入，单独判定 Linux 诊断与双平台验收。

```bash
python3 -B scripts/review-f3.py --test-rejections --linux-diagnostics docs/evidence/f3/amd64-recovery-20261226
```

### 依赖与负载核对

默认程序与 `86c8014` 的 [Linux 程序](evidence/f3/amd64-stability-20261225/linux/f2a.json)逐字节相同。[F2a](evidence/f3/amd64-recovery-20261226/linux/f2a.json) 和 [F2](evidence/f3/amd64-recovery-20261226/linux/f2.json) 均记录 8,122,633 字节、151 个包，包清单摘要相同。处理器版程序也没有变化，仍为 11,129,097 字节。相对该版本，纯 Web、数据、完整组合与恢复程序分别增加 24,576、28,672、24,576、24,576 字节，各自的包清单未变。默认 Host 未增加引擎、后台进程或监听端点。

[默认 F1 客户端](evidence/f3/amd64-recovery-20261226/linux/f1-metrics.json)测得每秒 1,403.23 笔写入，p95 为 9.24 毫秒，p99 为 12.27 毫秒，错误数为 0。下表使用 F2 的独立进程。每行描述 32 并发时的 3 批数据，每批 192 笔。变异系数取批速率的总体标准差除以平均值。每进程 2,016 笔总写入数还含预热及 1 和 8 并发各组。

| F2 配置 | 写入中位数/秒 | 速率变异系数 % | 最高 p99 毫秒 |
| --- | --- | --- | --- |
| `web` | 860.93 | 33.24 | 253.24 |
| `sqlite-local` | 465.13 | 17.54 | 202.38 |
| `sqlite-web` | 522.34 | 8.23 | 88.96 |
| `postgres-local` | 574.32 | 10.44 | 165.13 |
| `postgres-web` | 532.10 | 3.74 | 80.37 |

[`e40f2b5` 的纯 Web 短测](evidence/f3/amd64-recovery-20261226/diagnostics/e40f2b5-f2.json)包含一次 263.79 毫秒的 p99。另见[短测复核](f3-web-writes.zh-CN.md#web-bursts)、[36 对持续写入](f3-web-writes.zh-CN.md#web-series)和[混合读写短测](f3-web-writes.zh-CN.md#web-mix)。32 并发下，持续写入合并 p99 从 52.91 降至 44.56 毫秒，速率变异系数从 10.21% 升至 10.87%。持续写入最慢一批 p99 达 744.42 毫秒。相同改动用于纯写短测时，合并 p99 上升。[线程与存储采样](f3-web-writes.zh-CN.md#web-thread)定位了部分剩余等待。

[`c75ee01` 的另外 36 对实测](f3-web-writes.zh-CN.md#web-repeat)使用相同的两个纯 Web 程序。每对吞吐都有提高，增幅中位数为 19.22%。合并 p99 从 57.31 降至 51.43 毫秒。批速率变异系数从 11.29% 升至 12.42%。最高批次 p99 从 199.12 升至 359.98 毫秒。每版各有 3,456 批，其中每秒不足 800 笔的批次从 175 减至 56。以上只描述纯 Web 持续写入。

使用 [`6d5ddb2` 客户端复测](f3-web-writes.zh-CN.md#web-client)时，两个纯 Web 程序不变。每秒速率为 950.87 → 1122.24，合并 p99 毫秒数为 61.35 → 53.01，批速率变异系数的百分数为 12.43 → 13.26。改善对数与配对变化中位数分别为吞吐 36/36 (+18.31%)、p99 27/36 (-13.17%)、变异系数 14/36 (+6.73%)。

### 存储等待与背压

[Linux 报告](evidence/f3/amd64-recovery-20261226/linux/f3.json)的 `maintenance.observations` 含两条 `A09 cache` 检查。缓存重启或连接池扩容时，若端点变为隔离的事实服务，新连接会在加载数据之前拒绝读写。事实库保留 0 个键。[早期试验](notes/implemented/architecture/2026-12-24-projection-refresh.zh-CN.md)中两种情况各误写 1 个键。切回缓存端点后可再次回填展示数据。

将 Redis 暂停 2 秒后，[首次展示查询](../internal/workspace/cache_linux_test.go)在 SQLite 与 PostgreSQL 控制库组合下分别用时 77.55 和 79.88 毫秒，返回权威 SQL 数据。此后 3 次各用时 1.370～2.417 毫秒，重试时点保持不变。暂停期间仍能从 SQL 读到新提交的修订，恢复后更新缓存。另列的 `control_us` 计量 Redis 的 `CLIENT UNPAUSE` 命令用时。

两项 [`A12 stall` 检查](../internal/workspace/stalled_publisher_linux_test.go)均在 PostgreSQL 提交受阻时占用 2 个发布名额。排队满 32 个后拒绝下一笔写入。取消 16 个后补入 16 个，再拒绝一笔超额请求。读取分别用时 4.64 和 5.57 毫秒，均未看到未提交记录。放行后 34 笔获准写入全部完成。计入初始记录和重试，每库核实 36 条记录、回执和事件效果。另在数据源和 Host 各 3 轮的满载检查中，取消后回收名额最长用时 178 微秒。

<a id="external-evidence"></a>

### 独立应用可以复用哪些结果

在 `6d5ddb2` 上，[E01～E08 映射](acceptance-spec.zh-CN.md#external)指出以下证据缺口。当时[内置示例](../examples/headless/module.go)直接导入私有包，E01 记为 `blocked`。[Go 预览](go-preview.zh-CN.md)现已提供公开装配入口和独立模块。SDK 分发仍在 F4。

下表引用同一组 [F2a](evidence/f3/amd64-recovery-20261226/linux/f2a.json)、[F2](evidence/f3/amd64-recovery-20261226/linux/f2.json) 和 [F3](evidence/f3/amd64-recovery-20261226/linux/f3.json) 报告。被测应用、版本、负载和断言一致时直接引用原观测。其他情况复用驱动，只补缺失的核验。E04 和 E06 在执行前声明支持范围。

| 建议项 | 现有观测 | 仍需独立应用证明 |
| --- | --- | --- |
| E01 | F2a `abi` 和 F2 `artifacts` 标明独立构建的插件。 | 另建模块，仅用公开接口构建，完成注册、启停和升级。 |
| E02 | F2 `smoke`、[混合请求](f3-web-writes.zh-CN.md#web-mix)、F3 `pressure` 和 `lifecycles` 覆盖单条命令、突发与队列恢复。 | 按应用的批量契约检查部分失败。并发单笔写入无法证明批次原子性。 |
| E03 | F3 `maintenance` 包含 SQLite 和 PostgreSQL 迁移中断与回执保留。 | 核对应用自行设计的表、查询与索引在迁移、到期及回退后的结果，检查另一所有者。 |
| E04 | F2 `browser_tests` 和 F3 `http_restart` 验证内置 Web 接口。 | 验证每个声明的接入端的身份映射、拒绝、撤权、截止时间及回执权限。 |
| E05 | F3 `peer` 通过同一[外部客户端](../tests/f3/peer.py)核对重启时不同槽位的隔离。 | 用独立应用核对其自有配置和资源，保留同槽位排他。 |
| E06 | F2 `browser_tests` 使用 React，F3 `peer` 使用无界面 CLI。 | 针对同一业务意图和身份，对照各个支持的客户端。 |
| E07 | F2a 与 F2 `binaries` 标明默认与可选构建。F3 `lifecycles` 记录空闲开销。 | 按预先声明的资源预算实测应用启用与裁剪功能后的差异。 |
| E08 | F2a `recovery`、F2 `web_v1_sha256` 和 F3 `upgrade` 标明特定历史路径。 | 用真实存量数据和插件配对应用与 SDK 版本，验证兼容组合、不兼容拒绝与回退。 |

[独立构建检查](evidence/f3/amd64-recovery-20261226/diagnostics/external-repeat.json)使用 Go 模块 `example.org/consumer`，通过 `examples/headless` 读到 `example.transform.put@1.0.0` 和 1 项迁移。两次使用的调用方源码相同，基于 `86c8014` 和 `6d5ddb2` 构建的程序摘要一致。默认标签与组合标签下，根模块中含普通 Go 源文件的非内部库均只有该示例。将 `module.go` 和 `repository.go` 移至调用方后，构建在直接导入 `internal/core` 时失败。库自身可以使用私有依赖。调用方自定义模块仍需公开接口。

复现时分别用 `git archive` 将对应提交导出到 `framework`，在同级 `app` 下写入报告中的 `main.go` 和 `go.mod`，复制相应的 `framework/go.sum`。缓存锁定依赖后设置 `GOWORK=off`、`GOPROXY=off`、`GOTOOLCHAIN=local` 和 `GOFLAGS=-buildvcs=false`。在 `app` 执行 `go list -mod=mod -deps .`，按报告的只读参数构建并执行 `./consumer`。将列出的两个文件从 `framework/examples/headless` 复制到 `app/own` 后执行第二次构建。通过本地替换选定源码，本次未验证 SDK 分发。

### Redis 如何影响调用方的诊断

双 Host 检查使用独立进程。[另一项测试](../internal/storage/redis/client_linux_test.go)在子进程安装应用自己的日志器。[此前的 12 个进程检查](evidence/f3/amd64-recovery-20261226/diagnostics/adapter-logging.json)中，所有无关客户端操作都返回预期错误。`c75ee01` 在打开不存在的缓存后，3 次均抑制了无关客户端的日志回调。省略适配器时，回调保持 1 次。无关客户端的连接池各有 2 个名额，以避免后台拨号。

采用[修正方案](notes/implemented/architecture/2026-12-24-offline-storage-errors.zh-CN.md)后，打开失败、成功打开及关闭后均能收到回调。取消及到期的拨号保留原上下文状态。[试验构建](evidence/f3/amd64-recovery-20261226/diagnostics/adapter-logging-trial.json)与本轮 F2、F3 对应的 5 个 Linux 程序均逐字节相同。独立数据程序仍对自身整个进程关闭 go-redis 警告。其他调用方保留日志器的控制权。多个嵌入 Host 的全面隔离仍未验证。

<a id="idle-features"></a>

### 裁剪依赖与启动时停用功能

[E07](acceptance-spec.zh-CN.md#external) 诊断复用 [F2a 驱动](../tests/f2a/native.py)及 [F3 客户端](../tests/f3/peer.py)。默认 Host 含主程序共 151 个包，`fons_wasm` 构建为 191 个包。两份清单均匹配 F2a 摘要。默认构建已排除 wazero 与内部插件包。两版均未链接 PostgreSQL 和 Redis 客户端或工作区。后两项配置使用同一个 11,129,097 字节的程序。仅最后一项加 `--processors`，仍使用内置提供者，未安装插件。

[校准](evidence/f3/amd64-recovery-20261226/diagnostics/optional-idle-calibration.json)后，[空闲试验](evidence/f3/amd64-recovery-20261226/diagnostics/optional-idle.json)按 3 种配置的全部 6 种顺序执行。每个新进程完成 1 笔写入，在没有客户端请求的 30 秒内采样 31 次。复核身份、结果和回执后停机。下表先按进程取中位数，再按每种配置的 6 个进程计算中位数和范围。线程范围取全部样本。私有内存取 `smaps_rollup` 中的私有干净页与脏页之和。文件字节数为应用私有目录中普通文件的大小之和。

| 配置 | 数据库版本 | RSS KiB | RSS 范围 KiB | 私有内存 KiB | 系统线程 | 文件字节数 |
| --- | --- | --- | --- | --- | --- | --- |
| 默认 | 1 | 11232 | 11144–11388 | 10596 | 8–9 | 180602 |
| Wasm 构建，未启用 | 1 | 12878 | 12644–13036 | 12242 | 8–9 | 180602 |
| Wasm 构建，已启用 | 2 | 13446 | 13216–13592 | 12810 | 9 | 275362 |

558 个样本均有 10 个描述符、1 个套接字和 5 个文件。18 个窗口内，文件大小、进程存储读写字节数、写调用数与 100 Hz CPU 计数均未变化。该精度无法证明 CPU 消耗为零。未带 `--processors` 的两种方式均未创建插件目录或改变数据库结构。

处理器版未启用该功能时，常驻内存中位数比默认版高 1,646 KiB。另在[映射检查](evidence/f3/amd64-recovery-20261226/diagnostics/optional-idle-maps.json)里重复所有顺序，每个进程在 2 秒内采样 3 次。该次试验中两版常驻内存中位数相差 1,560 KiB，其中程序映射相差 1,516 KiB。程序映射列只计该程序文件的非匿名常驻页。匿名内存含私有副本。各列分别取中位数，映射页可能在进程间共享。

| 配置 | 合计 KiB | 程序映射 KiB | 匿名内存 KiB | 其他 KiB |
| --- | --- | --- | --- | --- |
| 默认 | 11248 | 7360 | 3220 | 668 |
| Wasm 构建，未启用 | 12808 | 8876 | 3264 | 668 |
| Wasm 构建，已启用 | 13550 | 8876 | 3976 | 668 |

需要裁掉处理器依赖时选用默认构建。已编译功能的体积与启用后创建的连接池或工作线程应分项核算。此次观测未设置新门槛，无法统计 Go 协程数量或判定拟议的独立应用是否满足空闲预算。

<a id="new-storage"></a>

### 找回中断请求，核查另一实例

[标准运行](evidence/f3/amd64-recovery-20261226/linux/f3.json)使用了 2 种独立客户端。`http_restart` 中客户端发完 31 笔 HTTP 请求，扣留第 32 笔请求的最后一个字节。在看到指定数量的 HTTP 200 响应头时强制终止自己启动的 Host，丢弃响应体。每格 3 个数字依次为实际观察到的成功响应头数、重启后确认已提交的笔数、原样重发的笔数。每次中断后都使用原存储重启。

| 程序和主库 | 1 个响应头后 | 8 个后 | 16 个后 | 每库最终写入数 |
| --- | --- | --- | --- | --- |
| 纯 Web、SQLite | 1 / 2 / 30 | 8 / 8 / 24 | 16 / 16 / 16 | 97 |
| SQLite + PG | 1 / 1 / 31 | 8 / 8 / 24 | 16 / 16 / 16 | 97 |
| PG | 1 / 1 / 31 | 8 / 8 / 24 | 16 / 16 / 16 | 97 |

9 次重启中观察到 75 个成功响应头，查到 76 笔提交，只重发了 212 笔。每个库中有 1 笔事先确认的写入和 3 组各 32 笔请求，最终各有 97 条记录和 97 份回执。2 种数据组合各产生 97 次事件效果、1 次任务效果，Redis 事实保持修订 1。重发前已检查之前的全部编号及最后 1 个不完整请求。处置方法见[操作指南](f3-recovery.zh-CN.md#interrupted-http)。

此前的 [8 轮复测](evidence/f3/amd64-recovery-20261226/diagnostics/http-interruptions.json)使用相同的测试源码和纯 Web 程序，当时的完整程序尚未改动 Redis 日志策略。在 24 个全新部署上强制退出 72 次，收到 600 个成功响应头，已提交 606 笔，2,304 笔操作中有 1,698 笔需要重发。这些数据与标准验收的 9 次重启分列。HTTP 效果检查未模拟物理断电。

`peer` 使用[导出的客户端](../tests/f3/peer.py)、[已有 F2a 驱动](../tests/f2a/native.py)与锁定的默认程序，在临时目录中执行。2 个库使用相同的应用名、模块名、相对数据库文件名与记录键。一侧停用模块、强制退出、进入恢复模式、重新启用并停止时，另一侧继续提供服务。交换角色后核对新旧结果，每个槽位各有 8 份回执。4 次跨窗口请求均被拒绝且未产生目标记录。这支持 [E05](acceptance-spec.zh-CN.md#external) 的进程隔离场景。独立应用装配的 Go API 仍需公开入口才能验证。

<a id="new-cycles"></a>

### 工作区负载、清理与空闲窗口

[标准](evidence/f3/amd64-recovery-20261226/linux/f3.json)与[长测](evidence/f3/amd64-recovery-20261226/linux/f3-extended.json)先写入 10,000 条记录，再按各档并发量分别运行 3 批。每批预热 32 笔，测量 192 笔。PG 的两个库均使用 PostgreSQL。SQLite + PG 使用 SQLite 控制库和 PostgreSQL 业务库。每档速率取 3 批中位数，最高 p99 取 9 批中的最大值。排空统计从这批流量结束开始，随后进入第 2 列所列活动阶段。

| 组合 | 活动分钟 | 1 并发/秒 | 8 并发/秒 | 32 并发/秒 | 最高 p99 毫秒 | 排空毫秒 |
| --- | --- | --- | --- | --- | --- | --- |
| PG | 3 | 192.57 | 485.13 | 501.48 | 86.46 | 21712 |
| SQLite + PG | 3 | 239.01 | 584.79 | 638.19 | 88.57 | 11136 |
| PG | 30 | 214.23 | 552.62 | 472.85 | 93.75 | 20281 |
| SQLite + PG | 30 | 289.66 | 694.04 | 703.20 | 66.00 | 10116 |

随后每轮并发写入 8 笔，并停用和重新激活编辑器。下表的 p95、p99 及最大值按各库的全部周期写入计算。箭头从 [`86c8014` 的实测](#cycles)指向 `6d5ddb2`。两版实测时段不同。另见控制程序先后次序的[交替试验](f3-latency.zh-CN.md#new-http)。

| 组合 | 活动分钟 | 请求数 | p95 毫秒 | p99 毫秒 | 最高毫秒 | 达到 100 毫秒的请求 | 停机毫秒 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| PG | 3 | 720 | 27.57 | 57.67 → 50.59 | 63.93 | 0 | 6 |
| SQLite + PG | 3 | 720 | 25.95 | 44.34 → 39.82 | 59.99 | 0 | 5 |
| PG | 30 | 7200 | 28.78 | 34.95 → 37.96 | 228.61 | 13 | 7 |
| SQLite + PG | 30 | 7200 | 23.78 | 32.44 → 35.24 | 224.53 | 16 | 46 |

长测 1,800 轮中仅 4 轮出现达到 100 毫秒的请求，合计占 14,400 笔中的 29 笔。各自前后相邻一轮的 8 笔请求均在 27 毫秒内完成。下表以毫秒列出单笔耗时。该原生负载未插入阶段探针，[发布计时](f3-latency.zh-CN.md#permit-overlap)对应其他进程。

| 组合 | 轮次 | 达到 100 毫秒的笔数 | 前一轮最高 | 本轮最低 | 本轮最高 | 后一轮最高 |
| --- | --- | --- | --- | --- | --- | --- |
| PG | 601 | 5 | 16.783 | 14.608 | 118.742 | 26.671 |
| PG | 823 | 8 | 16.053 | 140.409 | 228.613 | 14.898 |
| SQLite + PG | 61 | 8 | 26.848 | 157.767 | 224.534 | 20.909 |
| SQLite + PG | 772 | 8 | 18.449 | 204.910 | 215.485 | 17.434 |

混合与双 PostgreSQL 长测的清理分别用时 4,398 和 5,860 毫秒。两套配置各清理 19,216 条事件与 900 个任务，19,217 条业务记录全部保留。随后 30 分钟内，句柄分别保持在 30 和 22。

90 轮后每库各有 12,737 条记录及等量事件效果。900 轮后分别增至 19,217 条。任务效果分别为 91 次和 901 次。清理后各库保留 1 份受保护回执及 1 个任务。4 组停机时会话、流及工作线程均为 0。

每组空闲期与之前的活动期等长。峰值含测试进程。末 3 列只统计空闲样本，斜率单位为 MiB/分钟。结果仅适用于已观测的时间窗口。

| 组合 | 空闲分钟 | RSS 峰值 MiB | 句柄 | PG 连接 | 样本 | RSS 斜率 | 磁盘斜率 | 协程峰值 / 末值 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| PG | 3 | 33.45 | 22 | 9 | 19 | -0.3634 | -0.00740 | 9 / 9 |
| SQLite + PG | 3 | 38.74 | 30 | 8 | 19 | 0.0335 | 0.00641 | 9 / 9 |
| PG | 30 | 33.95 | 22 | 9 | 181 | -0.1624 | -0.00075 | 9 / 9 |
| SQLite + PG | 30 | 39.54 | 30 | 8 | 181 | -0.2084 | 0.00003 | 42 / 9 |

<a id="new-processor"></a>

### 处理器突发请求与流水线重启

[标准](evidence/f3/amd64-recovery-20261226/linux/processors.json)和[长测](evidence/f3/amd64-recovery-20261226/linux/processors-extended.json)先运行相同固定负载。分钟数指后续的流水线活动阶段。速率为各档并发 3 组每秒成功受理数的中位数。p99 一列取 9 组已受理请求的最高批次 p99。32 并发下的 576 次计时请求若被拒绝，须先确认无效果，再以同一编号重试。速率不含重试。回执数包含 1 笔已确认请求、预热、后续各轮和成功的重试。重启后核对记录与回执。末列取 2 次停机中较慢的一次。

| 分钟 | 配置 | 1 并发/秒 | 8 并发/秒 | 32 并发/秒 | 最高 p99 毫秒 | 32 并发拒绝数 | 回执 | 停机毫秒 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 3 | 内置 | 502.33 | 833.79 | 876.66 | 83.90 | 0 | 2017 | 13.36 |
| 3 | 1 个插件 | 168.22 | 382.97 | 370.11 | 44.43 | 320 | 2017 | 20.72 |
| 3 | 3 个插件 | 73.48 | 237.85 | 231.72 | 93.53 | 313 | 2785 | 42.68 |
| 30 | 内置 | 548.04 | 870.89 | 971.26 | 45.05 | 0 | 2017 | 7.67 |
| 30 | 1 个插件 | 155.93 | 409.16 | 374.08 | 64.99 | 326 | 2017 | 22.14 |
| 30 | 3 个插件 | 61.68 | 222.56 | 225.67 | 98.19 | 345 | 9697 | 45.94 |

三级插件链每次重新激活后以 8 并发受理 64 笔写入。箭头对比 [`86c8014`](#processor) 与 `6d5ddb2` 的重新激活中位耗时。速率变异系数和中位数使用各轮的速率。每轮只有 64 笔，最近秩 p99 与该轮最大值相同。另见[同一程序的多轮观测](f3-latency.zh-CN.md#processor-new)。

| 轮次 | 代际 | 激活中位毫秒 | 激活最高毫秒 | 速率中位数/秒 | 速率变异系数 % | 最高 p99 毫秒 | 达到 100 毫秒的轮次 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 12 | 13 | 28.58 → 16.53 | 25.25 | 213.37 | 11.22 | 79.26 | 0 |
| 120 | 121 | 17.35 → 18.95 | 41.92 | 217.04 | 9.24 | 87.12 | 0 |

峰值覆盖流水线的活动期与空闲期。增长率只统计空闲期，单位为 MiB/分钟。

| 空闲分钟 | 样本 | RSS 峰值 MiB | 句柄 | RSS 斜率 | 磁盘斜率 |
| --- | --- | --- | --- | --- | --- |
| 3 | 19 | 133.29 | 16 | -1.6716 | 0.00000 |
| 30 | 181 | 132.17 | 16 | -1.0429 | 0.00000 |

<a id="new-recovery"></a>

### 离线恢复与回退

两种主库均通过[原生核验](evidence/f3/amd64-recovery-20261226/linux/f3.json)，核对独立备份摘要、发布结果与 3 个 Web 制品。隔离副本推进到修订 2。在对该副本开放流量前回退到原部署，核对修订 1。升级副本拒绝旧窗口的新写入和不兼容程序。首次使用后，按未用副本核验时被拒绝。任务需要重新授权。

有一个 HTTP 请求和一个控制帧尚未传完时，SIGTERM 停机用时 27 毫秒。重启后重放，修订从 1 变为 2，任务效果恰好 1 次。请求或命令结果不明时请按[恢复指南](f3-recovery.zh-CN.md)操作。

### 找回丢失的发布结果并核对二次恢复

[命令行演练](evidence/f3/amd64-recovery-20261226/diagnostics/cli-output-loss.json)中，旧 Host、新 Host 和恢复程序均匹配 F3 报告。驱动关闭输出管道的读端，24 次发布均确认收到 `SIGPIPE`。6 轮升级回退各含 2 次备份和 2 次恢复。备份需另存的摘要和 `verify` 核实，恢复需在尚未使用的原目标上执行 `check-restore`。共核对 12 份发布清单。操作 ID 错误、缺少服务或目标已使用时均核验失败。

第 2 次恢复后，2 笔历史回执仍与原操作匹配，记录为修订 2，两个旧窗口都拒绝新写入。每条路径均保留 2 次事件效果和 1 次本地任务效果。Redis 仍需事实复核和显式接管。重放同一事实操作得到修订 1。新业务流量开放前回退，原记录仍为修订 1。

单独的[外部对账测试](evidence/f3/amd64-recovery-20261226/diagnostics/p9-joint.json)以相同源码构建带竞态检测的测试程序，用 overlay 修改测试驱动。两种主库各运行 2 轮，6 个步骤各用全新目标中断，共 24 次。分别核验所有权轮换、两次 SQL 提交、事实写入、启动文件发布前后。未发布的目标无法通过发布核验。已发布后，事实库离线或证据被改动时核验失败。已占用目标均拒绝再次恢复。

4 次二次恢复均拒绝使用首次对账证据。独立读取显示原 2 笔结果未知尝试的对账记录仍在，没有再次领取或对账。每条路径的测试外部进程只记录 2 次发送尝试。两个 SQL 结果均可读取。每个副本有 2 次事件效果和 1 次任务效果，未决项清零。演练只使用一次性测试服务。

[65,536 字节文件上限](evidence/f3/amd64-recovery-20261226/diagnostics/linux-file-limit.json)分别中断备份与恢复。均返回 `RESOURCE_EXHAUSTED` 和 `recovery.storage-limit`。部分备份集缺少有效清单，部分恢复无法启动。在已占用目标重试返回 `CONFLICT`。[Redis 诊断检查](evidence/f3/amd64-recovery-20261226/diagnostics/redis-output.json)在两种主库上分别验证了事实服务离线时只返回 1 条 `NOT_READY` 错误，原因为 `recovery.restored-facts`。该故障与缓存中断均未泄露测试端点。展示读取都能回退到权威 SQL，标准错误流中没有缓存警告。

### 核对提交途中丢失或迟到的消息

在 2 轮 [PostgreSQL 重启测试](evidence/f3/amd64-recovery-20261226/diagnostics/linux-cluster.json)中，每轮包含 8 个中断点和 9 个独立的传输故障。[测试](../internal/workspace/recovery_cluster_linux_test.go)分别丢弃提交请求、丢弃确认响应，或将请求扣留至恢复调用返回后才送达。18 次调用均返回 `COMMIT_UNKNOWN` 和 `retry=reconcile`，均未发布工作区。每轮都核对了源并成功恢复到全新目标。

表中列出独立核验已提交的目标。请求迟到时，先核对未决状态，送达后再次核对。两轮结果一致。超时后即刻查到空库，仍然不能据此复用目标。

| 中断位置 | 请求丢失 | 响应丢失 | 请求迟到并送达后 |
| --- | --- | --- | --- |
| 附加 SQL 库 | 无 | 附加库 | 附加库 |
| 主 SQL 库 | 附加库 | 两个 SQL 库 | 两个 SQL 库 |
| Redis 事实库 | 两个 SQL 库 | 两个 SQL 库及事实库 | 两个 SQL 库及事实库 |

### 模拟断电后保留下来的数据

[`e40f2b5` 的一次试验](evidence/f3/amd64-recovery-20261226/diagnostics/e40f2b5-control-failure.json)在 `pg-stage/extra` 时因磁盘没有易失变更而停止。单例复跑通过，未能解释首次失败。原先直接写入对照块后到发出串口信号之间可能发生另一次刷新。[测试盘](../tests/f3/media_disk.py)现改为确认对照块后立即暂停处理请求。先前刷新仍然有效，后续排队的请求随停机丢弃。[回归测试](../tests/f3/media_disk_test.py)在两种设备上提交相同的排队请求。这个竞态可以单独复现，原始日志未记录最后几步的指令顺序。

[64 MiB 镜像](evidence/f3/amd64-recovery-20261226/diagnostics/linux-media.json)共启动 41 次，覆盖 11 次突然停机、4 次文件系统写满和 5 次设备拒写。每次重启均核对原部署和全新恢复。已确认的 Redis 更新在原部署保留到修订 2，恢复副本处于修订 1。截短的 AOF 副本无法启动。[另设单文件限制](evidence/f3/amd64-recovery-20261226/diagnostics/linux-file-limit.json)分别验证备份与恢复在发布前失败。

[384 MiB PostgreSQL 与 Redis 镜像](evidence/f3/amd64-recovery-20261226/diagnostics/linux-postgres-media.json)共启动 23 次，11 个场景均重放 WAL。7 个停点的各库提交与事实暂存状态均符合预期。4 次拒写分别作用于两个库，2 个会话检查返回 `NOT_READY`，2 次提交返回 `COMMIT_UNKNOWN`，均未发布目标。两组镜像的 18 次突然停机均核对了停点与最终写入和刷新计数，每次重启都读到原来的 4 KiB 内容。此结果只适用于所测的虚拟设备。

<a id="new-windows"></a>

### Windows 仍待原生验收

GitHub Actions 在启动 `6d5ddb2` 的两项 Windows Server 2022 作业前报告账户限制。[处理器 51900635692](https://github.com/molicherry/Fons/actions/runs/51900635692)和[工作区 51900635517](https://github.com/molicherry/Fons/actions/runs/51900635517)均[未执行测试步骤](evidence/f3/amd64-recovery-20261226/diagnostics/windows-unstarted.json)。[`636c960` 的两项作业](evidence/f3/amd64-recovery-20261226/diagnostics/636c960-windows-unstarted.json)与 [`e40f2b5` 的两项作业](evidence/f3/amd64-recovery-20261226/diagnostics/e40f2b5-windows-unstarted.json)以及 [`c75ee01` 的两项作业](evidence/f3/amd64-recovery-20261226/diagnostics/c75ee01-windows-unstarted.json)均停在相同位置。[历史原生运行](#windows)只适用于 `1478e69`。

[Windows amd64 交叉编译](evidence/f3/amd64-recovery-20261226/diagnostics/windows-cross.json)使用 Go 1.26.0 及 `CGO_ENABLED=1`。vet 通过，生成 7 个 PE 程序，编译了 24 个包的测试和 2 套纯 Web 测试。默认程序与处理器版同上次 Windows 程序逐字节相同，其余 5 个有变化。这里只编译，未执行 Windows 程序。

CI 可用后，应在实测提交运行两项作业，核对产物与依赖锁。Windows 服务停机、ACL、锁、纯 Web 运行、恢复和负载仍需原生结果。ARM64 继续暂缓。虚拟设备故障无法覆盖物理断电或生产控制器行为。

<a id="results"></a>

## 2026 年 12 月 25 日实测结果

[索引](evidence/f3/amd64-stability-20261225/index.json)对应 `86c8014` 在 Linux amd64 上的运行。[Windows Server 2022](#windows) 未能启动该版作业，综合结论为 `incomplete`。ARM64 继续暂缓。下文计时使用 Go 1.26.0，Go 可使用 4 个逻辑处理器。PostgreSQL 17.12 保持同步提交，Redis 8.0.2 分开使用缓存与事实实例，SQLite 版本为 3.54.1。

Linux 默认程序与 151 个包的依赖清单均保持不变。每种配置的 7,200 次[生命周期写入](#cycles)中，全 PostgreSQL 的 p99 从 193.99 降至 34.95 毫秒，SQLite 控制库下从 181.35 降至 32.44 毫秒。120 轮[处理器长测](#processor)的重新激活中位耗时由 1,851.88 降至 17.35 毫秒。[恢复测试](#recovery)验证了两套虚拟磁盘上的 31 个故障场景，并单独测试 PostgreSQL 重启。

[独立程序三版对照](f3-latency.zh-CN.md#three)中，最后一版相对第一版在 32 并发下的 4 种数据配置均提高了吞吐中位数，降低了吞吐变异系数。每版 144 批中 p99 达到 100 毫秒的批次由 144 减为 10。8 并发仍有 PostgreSQL Web 尖峰，[加长 HTTP 对照](f3-latency.zh-CN.md#series)中两种配置的波动均有上升。生命周期请求总体 p99、短批最高 p99 和单笔请求的阶段耗时应分别解读。

在含本报告的检出中执行下列命令，克隆需有完整的 Git 历史。使用 Python 3.12。[复核器](../scripts/review-f3.py)检查文件清单、源码输入、Linux 原生门槛与部分专项诊断。[附加检查](f3-latency.zh-CN.md#three)另核对三版对照与前置流程的负载。复核确认内部一致性。运行器身份与新部署条件仍需独立核验。

```bash
set -euo pipefail
evidence="$PWD/docs/evidence/f3/amd64-stability-20261225"
review_dir="$(mktemp -d)"
git clone --quiet --no-hardlinks . "$review_dir/fons"
cd "$review_dir/fons"
git switch --detach 86c8014b23c6a724250dd47fe3d8431b5db99bc4
python3 -B scripts/review-f3.py --test-rejections --linux-diagnostics "$evidence"
```

### Linux amd64 回归检查

[F1](evidence/f3/amd64-stability-20261225/linux/f1.json) 通过 306 项测试。[默认 Host](evidence/f3/amd64-stability-20261225/linux/f1-metrics.json) 每秒写入 1,297.47 条，p95 为 11.26 毫秒，p99 为 14.17 毫秒，零错误。原 Go 客户端另测 7 轮，p99 的中位数为 8.154 毫秒，速率中位数为每秒 1,658.77 次。p99 范围为 6.775 至 9.943 毫秒，峰值 RSS 不超过 18,500 KiB。[SQLite 分析](f3-latency.zh-CN.md#default)保留较早出现的尖峰。

[F2a](evidence/f3/amd64-stability-20261225/linux/f2a.json) 通过 443 项测试。默认程序与[前版](evidence/f3/amd64-20261224/linux/f2a.json)逐字节相同，仍为 8,122,633 字节，依赖清单保持 151 个包。可选处理器构建增加 8,192 字节，达到 11,129,097 字节，依赖仍为相同的 191 个包。`processor/v1` 固定摘要、客体、内存镜像、Web SDK 锁和负载预算均未变。内置、单插件、流水线各运行 3 轮，每轮 210 条命令均与回执匹配。三组最高批次 p99 分别为 89.83、65.96 和 63.91 毫秒。

[F2](evidence/f3/amd64-stability-20261225/linux/f2.json) 通过 167 项单元检查、8 项浏览器检查与 4 项 SDK 测试。[F3](evidence/f3/amd64-stability-20261225/linux/f3.json) 通过 284 项维护和 4 项命令行检查。计数包含子测试。`TestNativeSmoke` 与 `TestNativeLifecycle` 另行计时，排除这两组后，[组合竞态检查](evidence/f3/amd64-stability-20261225/diagnostics/linux-combined-race.json)在 24 个包通过 845 项测试，零跳过。[声明清单](evidence/f3/amd64-stability-20261225/notices-index.json)核对了 16 种 Go 配置、3 个 Web 工程的 41 份原始文件。

两种控制库均通过独立备份摘要和发布核验，隔离升级至修订 2，回退后为修订 1。升级副本拒绝使用旧命令窗口发起的新写入，旧程序拒绝启动升级副本。首次使用后发布核验不再通过，任务授权需要重新确认。同时存在未完成的 HTTP 请求与控制帧时，SIGTERM 停机用时 9 毫秒。重启重放后修订从 1 推进至 2，任务效果恰为 1 次。

背压测试每层 3 轮。数据源满载时有 16 个执行者和 32 个等待者，Host 为 64 个执行者和 64 个等待者。每轮取消一半等待者后均能补满名额，结束时无残留。最长实测回收耗时为 329 微秒。

<a id="faults"></a>

### 按验收项查找故障恢复测试

下表链接到 `86c8014` [Linux 竞态结果](evidence/f3/amd64-stability-20261225/diagnostics/linux-combined-race.json)中通过的 24 项测试，按[验收规格](acceptance-spec.zh-CN.md)分组。每行只列出链接所述行为。Windows 原生验收及其余发行条件单独判定。

| 范围 | 检查项 | 关联检查 |
| --- | --- | --- |
| A01 | [PostgreSQL 接管等候已进入的写事务](../internal/storage/postgres/store_test.go#L162) | [接管响应丢失后重启，按已提交任期接管](../internal/storage/postgres/store_test.go#L332) |
| A02 | [部分启动失败后每项已登记资源仅清理一次](../internal/lifecycle/manager_test.go#L141) | [停止超时后保留仍被引用的提供者](../internal/lifecycle/manager_test.go#L211) |
| A03 | [记录和回执提交前进程终止](../tests/f1/crash_test.go#L84) | [区分回滚和提交后确认丢失](../internal/core/engine_test.go#L389) |
| A04 | [撤权影响查询、重放和提交](../internal/core/engine_test.go#L329) | [重新激活时复核版本与授权](../internal/plugin/reactivate_test.go#L14) |
| A05 | [控制操作结果不明时阻断准入](../internal/plugin/manager_test.go#L329) | [绑定变化使旧计划失效](../internal/core/engine_test.go#L292) |
| A06 | [在客体查询期间停用](../internal/plugin/wasm/image_test.go#L117) | [核对可复用编译结果的归属](../internal/plugin/wasm/image_test.go#L26) |
| A07 | [中断处理器发布、暂存和登记](../internal/plugin/crash_test.go#L65) | [恢复时核对 Web 制品集合](../internal/workspace/recovery_web_test.go#L88) |
| A08 | [超时、撤权或读失败后释放订阅](../internal/modules/webapi/hub_test.go#L115) | [浏览器验证纯 Web 与两种控制库](../tests/f2/native_test.go#L78) |
| A09 | [Redis 事实丢失响应后重启核对](../internal/storage/redis/facts_test.go#L54) | [数据源接管后拒绝过期写入者](../internal/storage/postgres/store_test.go#L266) |
| A10 | [在事件投递与确认之间中断](../internal/modules/events/handoff_test.go#L141) | [按本地、查询与人工策略核对中断任务](../internal/modules/tasks/queue_test.go#L242) |
| A11 | [在发布前后中断备份与恢复](../internal/workspace/recovery_faults_test.go#L231) | [按独立回执核对未决外部效果](../internal/workspace/recovery_external_test.go#L77) |
| A12 | [停机排空期间保持实例锁](../internal/workspace/stop_test.go#L103) | [控制与 HTTP 请求尚未完成时发送 SIGTERM](../tests/f3/signal_linux_test.go#L24) |

### Linux 独立负载

[前次 F2](evidence/f3/amd64-20261224/linux/f2.json)和[本次 F2](evidence/f3/amd64-stability-20261225/linux/f2.json)在不同时间运行。每种配置提交 2,016 次写入，停止后残留工作线程为 0。表中比较每档并发 3 个正式批次的速率中位数和最高批次 p99。32 并发时 5 种配置的速率均上升，p99 峰值均下降。8 并发时两种 PostgreSQL 配置以及纯 Web 的峰值上升。更多进程的分布见[交替对照](f3-latency.zh-CN.md#standalone)。

| F2 配置 | 8 并发每秒 | 8 并发 p99 毫秒 | 32 并发每秒 | 32 并发 p99 毫秒 | 新版 RSS 峰值 MiB |
| --- | --- | --- | --- | --- | --- |
| `postgres-local` | 200.49 → 478.35 | 124.38 → 255.29 | 344.16 → 513.13 | 217.60 → 77.21 | 22.0 |
| `postgres-web` | 221.31 → 464.13 | 124.84 → 161.72 | 206.65 → 488.00 | 424.07 → 135.81 | 26.3 |
| `sqlite-local` | 133.40 → 540.99 | 366.73 → 26.64 | 133.76 → 509.70 | 751.02 → 247.55 | 26.8 |
| `sqlite-web` | 323.33 → 555.30 | 135.46 → 22.50 | 371.97 → 535.35 | 297.76 → 155.49 | 31.8 |
| `web` | 664.22 → 842.06 | 24.68 → 91.46 | 664.85 → 857.75 | 241.51 → 56.79 | 26.6 |

<a id="cycles"></a>

### Linux 原生工作区负载

两版原生检查使用相同[预算](../tests/f3/budget.json)。箭头从 `b9aefc4` 的[前次运行](evidence/f3/amd64-20261224/linux/f3.json)与[加长阶段](evidence/f3/amd64-20261224/linux/f3-extended.json)指向 `86c8014` 的[本次运行](evidence/f3/amd64-stability-20261225/linux/f3.json)与[加长阶段](evidence/f3/amd64-stability-20261225/linux/f3-extended.json)。两次测量发生在不同时间，包含工作区全部变更和环境负载的影响。时间更接近的比较见单独交替运行的试验。

PG 表示两个库均为 PostgreSQL，SQLite + PG 表示 SQLite 控制库和 PostgreSQL 业务写入。第一张表覆盖生命周期流量前的固定负载。列出最终事件排空用时、9 个正式批次中的最高 p95 和 p99，以及各并发档位 3 个批次的速率中位数。排空计时从负载结束起算，不含运行期间已完成的投递。

| SQL | 轮次 | 排空秒 | 最高 p95 毫秒 | 最高 p99 毫秒 | 8 并发每秒 | 32 并发每秒 |
| --- | --- | --- | --- | --- | --- | --- |
| PG | 90 | 49.04 → 24.76 | 174.40 → 110.33 | 241.23 → 113.07 | 308.89 → 454.02 | 289.67 → 476.86 |
| SQLite + PG | 90 | 14.76 → 12.72 | 170.46 → 126.58 | 229.18 → 129.44 | 346.05 → 596.80 | 354.99 → 591.14 |
| PG | 900 | 68.36 → 20.47 | 234.26 → 65.29 | 296.66 → 75.97 | 209.09 → 558.83 | 232.35 → 539.73 |
| SQLite + PG | 900 | 19.09 → 10.61 | 150.87 → 48.73 | 186.88 → 56.63 | 345.82 → 672.43 | 378.19 → 742.13 |

随后每 2 秒一轮，每轮发送 8 次 HTTP 写入，同时执行会话、编辑器、任务与保留策略相关操作。下表将同一配置的所有请求汇总，按最近秩计算分位数。验收仍逐组检查每 8 次请求。每段活动后都运行同样时长的空闲观察。

| SQL | 轮次 | 写入数 | p50 毫秒 | p95 毫秒 | p99 毫秒 | 最大毫秒 | 超过 100 毫秒 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| PG | 90 | 720 | 34.29 → 18.19 | 71.64 → 37.80 | 110.13 → 57.67 | 156.85 → 73.91 | 12 → 0 |
| SQLite + PG | 90 | 720 | 41.96 → 15.37 | 106.52 → 28.33 | 152.67 → 44.34 | 196.19 → 51.53 | 46 → 0 |
| PG | 900 | 7200 | 44.24 → 16.07 | 112.56 → 27.04 | 193.99 → 34.95 | 756.31 → 95.59 | 520 → 0 |
| SQLite + PG | 900 | 7200 | 33.88 → 11.89 | 105.95 → 22.00 | 181.35 → 32.44 | 442.07 → 228.79 | 426 → 8 |

长测每次包含 900 组，每组 8 笔。每组只要有一笔超过阈值就计入。最长连续组数按每组至少一笔超过 100 毫秒计算。请求 p99.9 取 7,200 笔中的第 7,193 位，单组就能影响该值。组内最大值的 p99 取 900 组中的第 891 位。

| SQL | 请求 p99.9 毫秒 | 组内最大值的 p99 毫秒 | 超过 100 毫秒的组 | 全部 8 笔超过 100 毫秒的组 | 最长连续组数 | 超过 200 毫秒的组 |
| --- | --- | --- | --- | --- | --- | --- |
| PG | 497.445 → 58.891 | 233.665 → 43.179 | 127 → 0 | 20 → 0 | 5 → 0 | 15 → 0 |
| SQLite + PG | 274.446 → 196.674 | 229.093 → 37.451 | 125 → 1 | 9 → 1 | 7 → 1 | 19 → 1 |

混合配置超过 100 毫秒的 8 次写入全部集中在第 757 轮，耗时为 196.674 至 228.786 毫秒。PG 各轮最慢为 95.589 毫秒。生命周期报告保留每轮 8 次请求耗时。原生测试未记录每次操作的等待位置。另见[突发写入计时](f3-latency.zh-CN.md#overlap)和[吞吐波动](f3-latency.zh-CN.md#variance)专项对照。

资源表列出活动与空闲阶段观察到的峰值。每组 900 轮长测清理 900 个任务，保留 19,217 条业务记录以及仍在窗口内的 1 条事件、1 条回执和 1 个任务。停机后工作线程、流和会话均为 0。随后重新备份并独立核验事件下限、效果、发布制品与保留记录。

| SQL | 轮次 | 退役事件 | 清理毫秒 | 峰值 RSS MiB | 最多句柄 | 最多协程 | 单库 PG 连接数 | 停机毫秒 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| PG | 90 | 12,736 | 4424 | 33.1 | 22 | 9 | 9 | 17 |
| SQLite + PG | 90 | 12,736 | 2672 | 39.0 | 30 | 11 | 8 | 15 |
| PG | 900 | 19,216 | 5107 | 33.2 | 22 | 9 | 9 | 9 |
| SQLite + PG | 900 | 19,216 | 4397 | 39.6 | 30 | 44 | 8 | 35 |

两个 30 分钟空闲期各有 181 个样本。PG 与混合配置的常驻内存斜率分别为每分钟 −0.178 和 −0.145 MiB，磁盘斜率分别为每分钟 −0.00058 和 +0.00004 MiB。句柄数保持在 22 与 30。混合配置在第 890 秒一次采样有 44 个协程，相邻前后样本均为 9。两种配置在空闲段结束时均为 9。观察窗口不能证明无限期运行的资源上界。

<a id="processor"></a>

### 原生处理器负载

[短测](evidence/f3/amd64-stability-20261225/linux/processors.json)与[长测](evidence/f3/amd64-stability-20261225/linux/processors-extended.json)先执行相同的固定负载，首列为之后的流水线活动时长。速率为 3 个正式批次的每秒接纳中位数，每批 192 个请求。最高 p99 取全部 9 批中的成功请求分位数。32 并发突发请求被拒后，先核实无效果，再用相同 ID 各重试一次。重试不计入吞吐。两次停机之间重启并核对记录和回执。

| 活动分钟 | 配置 | 1 并发每秒 | 8 并发每秒 | 32 并发每秒 | 32 并发重试 | 最高 p99 毫秒 | 最长停机毫秒 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 3 | `builtin` | 498.79 | 871.61 | 945.60 | 0 | 35.30 | 12.89 |
| 3 | `single` | 139.79 | 337.35 | 334.91 | 330 | 46.03 | 23.72 |
| 3 | `pipeline` | 55.60 | 196.51 | 192.26 | 351 | 87.75 | 41.11 |
| 30 | `builtin` | 687.28 | 991.62 | 1048.49 | 0 | 36.65 | 13.15 |
| 30 | `single` | 163.61 | 378.56 | 412.45 | 312 | 44.71 | 20.58 |
| 30 | `pipeline` | 81.22 | 238.75 | 237.14 | 361 | 63.99 | 39.84 |

32 并发的正式批次中，拒绝原因均为 `plugin.resource-limit`，非预期错误为 0。单插件与流水线重试均成功。下表单独测量的生命周期突发写入均未被拒绝。

流水线每 15 秒停用一个提供者，核实拒绝后重新启用，随后 8 个客户端发出 64 次写入。每次重新激活都产生不同代际。每个活动阶段结束后空闲同样时长。箭头从[前次短测](evidence/f3/amd64-20261224/linux/processors.json)与[前次长测](evidence/f3/amd64-20261224/linux/processors-extended.json)指向候选版。速率与 p99 统计重新激活后的写入。[独立对照](f3-latency.zh-CN.md#processor)另测重新激活的 CPU 开销。

| 轮次 | 代际 | 回执 | 激活中位毫秒 | 最长激活毫秒 | 接纳中位数/秒 | 速率变异系数 % | 最高突发 p99 毫秒 | 新版 RSS 峰值 MiB |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 12 | 13 | 2,785 | 1678.88 → 28.58 | 2285.30 → 92.19 | 142.56 → 192.89 | 17.66 → 9.06 | 165.48 → 84.45 | 131.7 |
| 120 | 121 | 9,697 | 1851.88 → 17.35 | 2595.03 → 132.58 | 134.46 → 220.43 | 19.48 → 9.45 | 321.74 → 102.27 | 131.8 |

30 分钟空闲期的 181 个样本均为 16 个句柄，磁盘占用保持 63,566,548 字节，常驻内存从 126.48 降至 88.10 MiB。重放和重启后仍为 19,697 条记录和 9,697 条匹配回执。可选 Host 在原有 9 个名额中最多保留 1 份闲置编译结果，每次调用仍启动全新客体。停用最后一个活动提供者或重启后可能需要重新编译。

<a id="recovery"></a>

### 维护中断

[集群测试](evidence/f3/amd64-stability-20261225/diagnostics/linux-cluster.json)在 8 个停点重启 PostgreSQL 17.12，开启竞态检测运行两轮。仅暂存时，两个 SQL 目标均为空。附加库提交后立即中断，只在该库看到数据。两库提交后，可通过新连接核对两份回执。核验过程遇到中断时阻止发布。最终响应丢失时，对照文件和服务确认结果。[驱动首次运行](evidence/f3/amd64-stability-20261225/diagnostics/cluster-driver-failure.json)因解析符号链接而启动了 RDB 检查程序。修复后保留服务程序调用名。

[隔离磁盘](evidence/f3/amd64-stability-20261225/diagnostics/linux-media.json)为初始镜像和 20 种故障共启动 41 次。11 次突然停机均丢失未同步的对照写入。4 次文件系统写满和 5 次设备拒写覆盖了快照、Web 制品、发布及 Redis。每次重启都核对原部署和全新恢复结果。Redis 写入得到确认后，源数据为修订 2，备份恢复到修订 1。截断的 AOF 副本无法启动。[单文件检查](evidence/f3/amd64-stability-20261225/diagnostics/linux-file-limit.json)另将两次命令行进程的单文件写入限制为 65,536 字节。两个失败操作均未发布最终标记，都返回 `RESOURCE_EXHAUSTED` 和 `recovery.storage-limit`。

[PostgreSQL 与 Redis 联合镜像](evidence/f3/amd64-stability-20261225/diagnostics/linux-postgres-media.json)又启动 23 次。7 次硬关机均丢失未刷盘对照。[较早一次试验](evidence/f3/amd64-stability-20261225/diagnostics/4e21ea0-guest-failure.json)中 WAL 写进程先失败，检查却仍要求 `COMMIT_UNKNOWN`。未通过的案例没有阶段跟踪或重启结果。修正后分别在 2 个数据库模拟提交前会话丢失，以及最终检查通过后设备拒写。两次会话检查失败都返回 `NOT_READY` 和 `recovery.sql-session`。2 次提交尝试都返回 `COMMIT_UNKNOWN` 和 `workspace.commit`。全部 4 次均记录真实 I/O 错误，部署未发布。

附加库上的两种失败都留下两个空 SQL 目标。主库上的两种失败都只有附加库已提交。11 次重启均重放 WAL，在启动应用前检查两个数据库，并成功恢复到新库。两组镜像合计 5 个已写入的事实库均匹配原回执及新所有权。仅完整发布的部署能核实丢失的恢复响应。[首次夹具](evidence/f3/amd64-stability-20261225/diagnostics/postgres-seed-failure.json)遗漏 PostgreSQL 模块目录，准备数据前即退出。修正后镜像包含所需空目录。针对附加库的独立[会话检查](evidence/f3/amd64-stability-20261225/diagnostics/postgres-repeat-check.json)和[提交](evidence/f3/amd64-stability-20261225/diagnostics/postgres-repeat-commit.json)复测得到相同结果。这两次单项复测不计入启动总数。

完成验证前保持写入者隔离。`-pin-out` 生成的回执可能在备份清单发布前就已持久化，须使用独立摘要验证整套备份。丢失恢复响应时，在首次启动前运行 `check-restore`。若只有部分服务提交，保留目标供核查，另选全新目标恢复。详见[切换与回退步骤](f3-recovery.zh-CN.md)。

64 次虚拟机启动模拟一台带有显式写屏障的易失性虚拟设备。物理断电、副本故障切换和外部独立写入仍需另测。ARM64 继续暂缓。

### 连续两次恢复期间丢失命令输出

另一次 [Linux 命令行演练](evidence/f3/amd64-stability-20261225/diagnostics/cli-output-loss.json)在每次备份和恢复前关闭标准输出管道的读端。3 个程序的摘要与原生测量一致。两种 SQL 配置都包含 PostgreSQL 业务库、3 个 Web 制品以及独立的 Redis 服务，各执行 3 遍。12 次备份与 12 次恢复命令全部收到 `SIGPIPE` 并退出。独立导出的 12 份摘要互不相同。逐份核查清单，并用对应的独立摘要验证备份。每份副本均在激活前用原操作核对两次。使用不同的操作、缺少服务或目标已经启用时核验失败。

首次恢复后，副本上的一次隔离写入使修订从 1 增至 2。对其备份后恢复到第三套服务。两份已保存结果均能读取及重放。来自两个旧窗口且此前未使用的操作 ID 均不能发起写入。事件效果 2 次，本地任务效果 1 次，事实仍为修订 1。原部署在修订 1 仍可回退。演练未将外部流量接入隔离副本。

在 Linux amd64 使用 `86c8014` 私有检出、[原有夹具和参数](../scripts/verify-f3.py)与[升级驱动](../tests/f3/upgrade_test.go)复现。审阅 `edits_without_key_setup`。省略的那一行按[原辅助程序](../tests/f3/process_test.go)的做法只向子进程提供密钥。运行 `TestNativeUpgrade` 前核对插桩文件的摘要。只有测试程序使用 overlay。

### 对账期间中断恢复

[联合演练](evidence/f3/amd64-stability-20261225/diagnostics/p9-joint.json)组合了[外部回执测试](../internal/workspace/recovery_external_test.go)与[进程退出点](../internal/workspace/recovery_faults_test.go)。测试目标持久化查询核对策略的请求后丢失响应，又持久化人工核对策略的请求后以 86 退出。每次执行效果前先计数。两种 SQL 配置均增加 PostgreSQL 附加源、Redis 事实、缓存和事件，开启竞态检测后各跑两遍。每次都拒绝缺失的导出和 10 种错误导出。每次用目标独立提供的回执，在 6 套全新隔离目标上恢复。恢复子进程在指定位置以 84 退出。

| 最后到达位置 | 附加库提交 | 主库提交 | 已对账 | Redis 事实回执 | 已发布 |
| --- | --- | --- | --- | --- | --- |
| `rotated` | 0 | 0 | 0 | 0 | 0 |
| `commit/extra` | 1 | 0 | 0 | 0 | 0 |
| `commit/primary` | 1 | 1 | 2 | 0 | 0 |
| `facts` | 1 | 1 | 2 | 1 | 0 |
| `before-bootstrap` | 1 | 1 | 2 | 1 | 0 |
| `bootstrap-published` | 1 | 1 | 2 | 1 | 1 |

1 表示该停点的 4 次检查均观察到对应结果。启用任何副本前，通过独立 SQL 连接检查。SQLite 的镜像与附属文件另取私有副本检查。主库提交前，SQLite 保留源快照和原所有权，已确认数为 0。PostgreSQL 主库此时没有应用表。主库提交后，两次确认都与原发送键、摘要和回执引用匹配。尝试记录仍为未知，任务标记为成功。Redis 使用新 SQL 所有权核验已存回执。

24 个目标均拒绝在原处再次恢复。只有已发布的 4 份副本能通过 `check-restore`，重启 Redis 后仍能通过。事实服务不可用或改动导出时，核验失败。再次备份并恢复到全新服务时，待核效果为零，传入旧导出会被拒绝。每次运行结束时，测试目标调用总数恰为 2，重复领取 0 次，保留两份原始确认、2 次事件效果、1 次本地任务效果和修订 1 的事实。实际操作仍须停止所有发送者并核查外部提供商记录。

复测时在同一检出中审阅 `edits` 内的测试替换，用 `gofmt` 格式化并核对 `overlay_sha256`。使用 `-race -trimpath -buildvcs=false -tags fons_web,fons_data,fons_recovery` 与临时 Go overlay 构建工作区测试程序。准备匹配的 `FONS_F3_HOST` 和一次性测试服务，在 `internal/workspace` 执行 `TestRecoveryExternal`。

4 次中断事实服务时，测试进程都在结构化错误之外输出了带套接字路径的 [Redis 驱动警告](evidence/f3/amd64-stability-20261225/diagnostics/p9-connection-output.json)。这里只保留计数。后续处理见[错误输出记录](notes/implemented/architecture/2026-12-24-offline-storage-errors.zh-CN.md)。

### 核验时的 Redis 连接错误

在两种 SQL 配置下，[原版命令](evidence/f3/amd64-stability-20261225/diagnostics/redis-output-original.json)检查特意缺失的事实服务时，标准错误输出有两行。仅第二行是预期的 `NOT_READY` 与 `recovery.restored-facts`。可选缓存回退时能读到正确的 SQL 记录，同时输出一条警告。两种情况下驱动都输出了私有套接字标记。报告仅包含计数、标记检查结果和公开错误字段。

一次[私有试验](evidence/f3/amd64-stability-20261225/diagnostics/redis-output-trial.json)在首次创建客户端前设置一次静默的驱动日志器。两种配置检查事实服务时均只返回一个有效的 JSON 错误，缓存回退时无警告。报告用 SHA-256 标识二进制与测试插桩。此次试验使用了修改的程序。上面的原生结果仍对应 `86c8014`。

<a id="redial"></a>

### 可选缓存重新建连

[Linux 测试](evidence/f3/amd64-stability-20261225/diagnostics/cache-reconnect.json)让临时套接字链接先指向一次性缓存，再切换到空的独立 Redis 事实服务。一例停掉原服务，另一例占住已建立的池连接以迫使连接池另开连接。原版 `86c8014` 适配器在两种情形均放行查询、调用 1 次加载器并在错误的服务中创建 1 个缓存键。使用独立客户端计数。两套服务都没有用户数据。

试验在每条物理连接上核对角色、内存策略、持久化设置和事实数据集是否存在。两轮 4 次端点切换均在回源前阻断，事实库保持为空，换回正确端点后可重建缓存。该检查假设已打开的连接所用服务的管理配置稳定。修改运行中服务的策略或提升副本仍需要维护窗口。

第二项测试在已预热的缓存上收到 `CLIENT PAUSE 2000 ALL` 确认。试验在展示查询失败后，将同代次的下一次缓存探测推迟 1 秒，期间继续查询 SQL，记录推进至修订 2。原版 4 次读取均等待缓存。最初的夹具在收到 `CLIENT UNPAUSE` 的控制响应后才检查退避，两个构建都未通过。改为在暂停期间检查，单列等待控制响应的时间。调整后的试验开启竞态检测，正反序各运行一次。

| 展示测试 | 首次查询 4 个样本（毫秒） | 后续 12 次中位数（毫秒） | 后续 12 次范围（毫秒） | 控制响应（毫秒） |
| --- | --- | --- | --- | --- |
| `86c8014` | 202.916–204.130 | 204.639 | 203.102–274.718 | 625.840–791.866 |
| 连接核查与退避 | 202.892–204.545 | 1.713 | 1.127–3.543 | 1,522.397–1,616.904 |

两版均使用 200 毫秒缓存超时。暂停期间的展示查询都返回 SQL 数据，标记允许陈旧时间为零。Redis 恢复后，改动版可以重新命中。此处走本地展示路径，HTTP 和命令写入另行测量。

在一次性 Linux amd64 主机上复现时，先审阅[源码差异](evidence/f3/amd64-stability-20261225/diagnostics/cache-reconnect-plan.json)，按记录中的 overlay 摘要核对 Go 文件。仅对 `86c8014` 的临时副本应用改动。按报告中的次序和测试命令执行，使用 `GOMAXPROCS=4` 和 F2 相同的隔离服务变量。前两次运行保留原先的计时错误。全程不使用生产 Redis 地址。

<a id="lookup"></a>

### 暂停 Redis 时的展示读取计时

[展示读取试验](evidence/f3/amd64-stability-20261225/diagnostics/cache-lookup.json)以上述[重连试验](evidence/f3/amd64-stability-20261225/diagnostics/cache-reconnect-plan.json)的调整版为对照。两版均检查每条连接，展示查询失败后暂缓再次探测 1 秒。唯一变量是已建立连接池的查询预算。25 毫秒版只用子上下文包围 `Get`，授权、SQL 回退和回填仍使用原上下文。每次运行使用未启用竞态检测的新进程。预算顺序为 200、25、25、200、25、200、200、25 毫秒。

每行合计 4 个进程对同一热点记录的 1,024 次读取。每个进程在固定并发下分组完成 256 次读取。速率为读取数除以各组从放行到全部结束的时间之和。表中列出 4 次速率的中位数与总体变异系数。请求计时不包含结果校验。

| 存储 | 并发 | 预算（毫秒） | 命中 | p50（毫秒） | p99（毫秒） | 最大（毫秒） | 中位每秒 | 变异系数（%） |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| SQLite | 1 | 200 | 1024 | 0.104 | 0.399 | 1.175 | 7835.9 | 5.21 |
| SQLite | 1 | 25 | 1024 | 0.112 | 0.538 | 3.230 | 8009.9 | 21.86 |
| SQLite | 8 | 200 | 1024 | 0.222 | 1.461 | 4.326 | 14891.5 | 14.52 |
| SQLite | 8 | 25 | 1024 | 0.250 | 2.672 | 4.191 | 14491.3 | 18.54 |
| SQLite | 32 | 200 | 1024 | 0.834 | 3.028 | 5.860 | 16255.5 | 16.79 |
| SQLite | 32 | 25 | 1024 | 0.746 | 2.796 | 4.667 | 18954.6 | 10.92 |
| PG | 1 | 200 | 1024 | 0.293 | 1.154 | 4.480 | 2875.7 | 10.38 |
| PG | 1 | 25 | 1024 | 0.255 | 1.701 | 3.552 | 3400.7 | 18.45 |
| PG | 8 | 200 | 1024 | 0.619 | 1.580 | 1.854 | 8921.1 | 13.98 |
| PG | 8 | 25 | 1024 | 0.566 | 2.070 | 2.291 | 9929.0 | 13.40 |
| PG | 32 | 200 | 1024 | 1.298 | 6.768 | 7.942 | 14538.5 | 36.67 |
| PG | 32 | 25 | 1024 | 1.127 | 2.635 | 4.079 | 15893.5 | 9.89 |

Redis 确认 `CLIENT PAUSE 2000 ALL` 后，每个进程先跑 1 组，再跑 3 组。首组在 4 次运行中合计 4、32 或 128 次读取。后续合计 12、96 或 384 次。计时覆盖整个展示调用，包含 SQL 返回结果。部分请求访问连接池时，首个探测可能已经失败。

| 存储 | 并发 | 预算（毫秒） | 首组中位（毫秒） | 首组最大（毫秒） | 后续中位（毫秒） | 后续最大（毫秒） | 最慢连续 4 组（毫秒） |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SQLite | 1 | 200 | 201.180 | 201.298 | 0.171 | 0.240 | 201.964 |
| SQLite | 1 | 25 | 26.611 | 28.423 | 0.142 | 0.306 | 28.816 |
| SQLite | 8 | 200 | 202.652 | 204.418 | 0.154 | 1.307 | 209.449 |
| SQLite | 8 | 25 | 26.955 | 29.875 | 0.122 | 0.506 | 31.896 |
| SQLite | 32 | 200 | 202.467 | 208.247 | 0.181 | 2.156 | 216.484 |
| SQLite | 32 | 25 | 27.930 | 29.008 | 0.265 | 2.560 | 36.483 |
| PG | 1 | 200 | 202.093 | 224.704 | 1.044 | 5.909 | 233.080 |
| PG | 1 | 25 | 26.905 | 35.603 | 0.961 | 4.316 | 46.702 |
| PG | 8 | 200 | 212.729 | 223.277 | 1.535 | 4.590 | 232.960 |
| PG | 8 | 25 | 35.190 | 48.885 | 1.462 | 3.562 | 55.573 |
| PG | 32 | 200 | 211.242 | 220.191 | 3.452 | 9.320 | 242.674 |
| PG | 32 | 25 | 34.302 | 42.212 | 3.095 | 6.445 | 58.265 |

暂停期间各组都从 SQL 返回修订 1，标示允许陈旧时间为零。48 个案例逐一将记录推进至修订 2，在解除暂停前确认 SQL 回退，并在服务恢复后核实新修订能命中缓存。等待 `CLIENT UNPAUSE` 控制响应的耗时单列。上下文预算无法限定进程调度或调用其他部分的耗时。

### 延长正常运行阶段

[复测](evidence/f3/amd64-stability-20261225/diagnostics/cache-lookup-long.json)中，每个进程在每种配置下完成 4,096 次正常读取。两版均包含对取消、重试范围和首次建连权限的调整。首次连接使用缓存本已需要的 `EXISTS`。保持原有 2 种预算、并发组顺序、暂停及恢复检查。每行展示从 200 到 25 毫秒的变化，两侧分别包含 16,384 次正常读取。报告附有探针源码及相对前一项连接实验的改动。

| 存储 | 并发 | 命中 | 正常 p99（毫秒） | 中位每秒 | 变异系数（%） | 首组最大（毫秒） | 后续最大（毫秒） |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SQLite | 1 | 16384 → 16384 | 0.601 → 0.531 | 6163.7 → 7191.1 | 14.36 → 20.01 | 207.387 → 26.461 | 1.403 → 0.359 |
| SQLite | 8 | 16384 → 16384 | 2.110 → 1.921 | 17919.3 → 14381.3 | 27.00 → 17.40 | 209.079 → 27.703 | 0.696 → 1.773 |
| SQLite | 32 | 16384 → 16384 | 3.836 → 3.194 | 16509.1 → 18291.4 | 19.94 → 6.05 | 206.153 → 31.514 | 3.177 → 2.905 |
| PG | 1 | 16384 → 16384 | 1.027 → 0.767 | 3265.5 → 3341.7 | 11.23 → 7.61 | 209.153 → 27.132 | 1.064 → 0.795 |
| PG | 8 | 16384 → 16384 | 1.246 → 1.994 | 10928.5 → 9521.6 | 4.31 → 8.52 | 212.895 → 37.899 | 2.860 → 10.676 |
| PG | 32 | 16384 → 16384 | 4.085 → 5.068 | 16902.4 → 15577.9 | 15.36 → 16.90 | 224.541 → 43.462 | 8.150 → 6.839 |

### 适配器只设一个时限

嵌套时限的加长试验中，两个 8 并发组合的速率中位数均下降。接下来 2 项对照只在 Redis 适配器设置一次时限。分别比较 200 毫秒与 [25 毫秒](evidence/f3/amd64-stability-20261225/diagnostics/cache-lookup-interleaved.json)和 [75 毫秒](evidence/f3/amd64-stability-20261225/diagnostics/cache-lookup-75.json)。每种存储和并发组合使用 4 个进程，各用 128 次读取预热。每个进程在同一连接池上执行 32 批，每批 512 次读取，批次间正反序切换预算。第一个和最后一个进程先用 200 毫秒，中间 2 个进程先用候选预算。只有测试探针可切换预算。

箭头表示从 200 毫秒到候选预算的变化。每侧有 64 批合计 32,768 次读取。p99 汇总全部读取。速率中位数和变异系数按批次计算。配对变化是相邻 64 对批次速率相对变化的中位数。最后 2 列分别统计候选速率更高或 p99 更低的对数。两项试验各有自己的对照。

| 存储 | 并发 | 预算（毫秒） | 命中 | p99（毫秒） | 中位每秒 | 变异系数（%） | 配对变化（%） | 速率更高 | p99 更低 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| SQLite | 1 | 25 | 30720 → 30532 | 0.3631 → 0.3840 | 8037.8 → 8025.9 | 12.24 → 16.36 | -1.01 | 31 | 35 |
| SQLite | 8 | 25 | 30208 → 30436 | 0.7337 → 0.7451 | 18722.2 → 18695.3 | 11.90 → 14.44 | -0.88 | 31 | 32 |
| SQLite | 32 | 25 | 32768 → 32768 | 1.7604 → 1.7335 | 22753.9 → 22572.6 | 12.66 → 10.31 | -0.59 | 28 | 31 |
| PG | 1 | 25 | 32768 → 32768 | 0.6960 → 0.6409 | 3506.2 → 3502.1 | 10.48 → 9.53 | -0.17 | 31 | 40 |
| PG | 8 | 25 | 32768 → 32768 | 1.2272 → 1.3368 | 10348.4 → 10454.2 | 10.23 → 9.53 | -1.00 | 28 | 26 |
| PG | 32 | 25 | 32768 → 32768 | 2.7178 → 2.4708 | 16568.2 → 16972.2 | 12.00 → 8.59 | 2.05 | 36 | 35 |
| SQLite | 1 | 75 | 32768 → 32768 | 0.4560 → 0.4435 | 7686.7 → 7759.8 | 17.90 → 18.62 | 1.45 | 35 | 32 |
| SQLite | 8 | 75 | 32768 → 32768 | 0.7519 → 0.7069 | 19359.8 → 19410.1 | 14.67 → 13.08 | -2.93 | 28 | 30 |
| SQLite | 32 | 75 | 32768 → 32768 | 1.9405 → 2.1591 | 21996.4 → 21405.0 | 14.97 → 14.24 | -1.37 | 26 | 25 |
| PG | 1 | 75 | 32768 → 32768 | 0.7829 → 0.7391 | 3409.8 → 3401.8 | 17.48 → 13.63 | -0.34 | 30 | 37 |
| PG | 8 | 75 | 32768 → 32768 | 1.3971 → 1.1858 | 10625.4 → 10865.7 | 12.69 → 10.44 | 2.59 | 38 | 39 |
| PG | 32 | 75 | 32768 → 32768 | 2.5833 → 2.5938 | 17800.5 → 17439.4 | 13.18 → 11.70 | -2.61 | 26 | 32 |

25 毫秒试验中，SQLite 控制库的两个案例在 25 毫秒批次开始回退，之后两种预算都发生未命中。相应批次中最长调用为 61.627 和 58.993 毫秒。批次间共享重试期限，9,176 次 SQL 回退无法独立归因到各自的预算。返回数据都正确。75 与 200 毫秒试验合计 393,216 次全部命中。配对速率变化为 −2.93% 到 +2.59%，6 组中有 5 组的速率变异系数下降。两组 32 并发在 75 毫秒预算下 p99 上升，速率中位数下降。下一步检查故障响应，正常吞吐没有一致改善。

### 暂停 Redis 时的固定预算对照

[复测](evidence/f3/amd64-stability-20261225/diagnostics/cache-lookup-fixed.json)中，每个进程在每种配置下完成 512 次正常读取。两份构建使用固定预算，无计时开关。候选版直接在适配器设置 75 毫秒。保留相同的运行顺序、暂停及恢复检查。每行展示从 200 到 75 毫秒的变化，两侧分别包含 2,048 次正常读取。报告附有探针源码及相对前一项连接实验的改动。

| 存储 | 并发 | 命中 | 正常 p99（毫秒） | 中位每秒 | 变异系数（%） | 首组最大（毫秒） | 后续最大（毫秒） |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SQLite | 1 | 2048 → 2048 | 0.588 → 0.431 | 7266.8 → 7941.5 | 14.89 → 18.48 | 216.252 → 76.652 | 1.295 → 0.465 |
| SQLite | 8 | 2048 → 2048 | 1.214 → 1.096 | 14034.6 → 16377.4 | 10.72 → 25.97 | 205.536 → 78.999 | 3.012 → 2.511 |
| SQLite | 32 | 2048 → 2048 | 2.749 → 2.366 | 19061.9 → 20782.9 | 12.32 → 11.52 | 210.367 → 79.464 | 3.667 → 4.160 |
| PG | 1 | 2048 → 2048 | 1.581 → 0.939 | 2846.9 → 3158.9 | 16.80 → 12.68 | 203.126 → 79.215 | 1.279 → 1.168 |
| PG | 8 | 2048 → 2048 | 1.291 → 1.649 | 10517.4 → 9088.0 | 10.93 → 7.76 | 223.074 → 90.036 | 3.343 → 5.989 |
| PG | 32 | 2048 → 2048 | 4.272 → 6.228 | 14269.8 → 14639.2 | 10.40 → 16.26 | 216.481 → 100.104 | 11.477 → 6.553 |

24,576 次正常读取全部命中。48 个案例在 Redis 暂停期间均从 SQL 读到修订 2，随后从缓存恢复该修订。首组最慢展示调用从 223.074 降至 100.104 毫秒，后续从 11.477 降至 6.553 毫秒。使用 75 毫秒时 PostgreSQL 控制库 8 并发的速率下降，两个并发档的 p99 均上升。候选版为该可选查询设置 75 毫秒预算以缩短停顿，并给通常的调度波动留出余量。初始连接、提交后的更新和 SQL 各有自己的时限。首组实测最大值仍超过 100 毫秒。

<a id="windows"></a>

### Windows 证据与限制

Windows Server 2022 在 `1478e69` 上完成[处理器](https://github.com/molicherry/Fons/actions/runs/51655326956)和[工作区](https://github.com/molicherry/Fons/actions/runs/51655326920)任务。[历史索引](evidence/f3/amd64-stability-20261225/diagnostics/native-1478e69/index.json)将 12 个文件绑定到该提交。独立检出此版本后复核了结果与 3 项处理器固定摘要。F1 通过 289 项，F2a 通过 430 项，F2 通过 131 项单元测试和 8 项浏览器检查，F3 通过 257 项维护测试和 3 项命令行检查。全 PostgreSQL 的排空时间为 22.954 秒。SQLite 控制库与 PostgreSQL 业务库组合用时 109.617 秒，上限 120 秒。SCM 两次停机耗时为 150 和 25 毫秒。

因账户限制，GitHub Actions 无法在 `86c8014` 启动[处理器](https://github.com/molicherry/Fons/actions/runs/51708860693)和[工作区](https://github.com/molicherry/Fons/actions/runs/51708860629)作业。[作业记录](evidence/f3/amd64-stability-20261225/diagnostics/windows-unstarted.json)也包含 `601323e`、`1573e9a`、`210a388`、`4e21ea0` 与 `7bfc51f`。未执行任何测试步骤。候选版的 Windows 服务、ACL、停机、锁、恢复和计时检查仍待原生验证。

[Linux 交叉编译](evidence/f3/amd64-stability-20261225/diagnostics/windows-cross.json)使用 Go 1.26.0、`GOOS=windows`、`GOARCH=amd64`、`CGO_ENABLED=1` 及原编译参数，执行 `go vet`、生成 7 个 amd64 PE 程序，并为 24 个包编译测试。默认 Host 与处理器 Host 都与先前 Windows 原生程序逐字节一致。默认版为 7,785,472 字节、168 个包。原先记录依赖清单的 5 种构建均保持清单一致。Web、数据、完整、恢复和服务程序摘要有变化。[首次交叉编译](evidence/f3/amd64-stability-20261225/diagnostics/windows-cross-cgo0.json)使用 `CGO_ENABLED=0`，默认程序大小相同但摘要不同。各次交叉编译均未运行 Windows 程序。

与 [`7bfc51f`](evidence/f3/amd64-stability-20261225/diagnostics/7bfc51f-windows-cross.json) 相比，默认版、处理器与 Web 程序逐字节一致。7 个构建的依赖清单和程序体积都保持不变。数据、完整、恢复和服务程序的摘要发生变化，24 个测试程序中有 8 个摘要变化。当前 `86c8014` 仍需两项原生作业。
