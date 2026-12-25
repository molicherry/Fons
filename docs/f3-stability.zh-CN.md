# F3 amd64 延迟与恢复核验

[English](f3-stability.md) | 简体中文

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

每个数据库分别进行 2 次拒写试验。`pg-precheck/extra` 与 `pg-precheck/primary` 通过独立对照表上的新写入，让服务器在检查保留会话前停机。重启后该写入必须不存在。`pg-rotated` 和 `pg-commit/extra` 的设备拒写分别等到对应会话检查成功后才启用。`fons.media-postgres/v2` 报告将每项失败关联到目标、阶段、公开错误码、原因和重试策略。附加库提交后硬关机与随后主库提交报错会留下相同的持久化 SQL 行，两者的诊断不同。

## 在 Linux 检查 Windows 编译

Windows 作业待执行时，将上一次成功的 Windows `f2a.json`、`f2.json` 和 `f3.json` 放在同一目录，单独运行[编译检查](../tests/f3/windows_build.py)，与计时测试错开。使用 Linux amd64 的 Go 1.26.0 和被测提交的干净检出。脚本面向 Windows amd64，设定 `CGO_ENABLED=1`，检查没有包需要 C 编译器。它检查 PE 文件头并清除临时可执行文件，不执行 Windows 代码。服务、ACL、恢复和延迟仍需要 Server 2022 作业验证。

```sh
python3 -B tests/f3/windows_build.py --reference "$PREVIOUS_WINDOWS" --out "$OUT/windows-cross.json"
```

## 单独测量 PostgreSQL 所有权查询

使用干净的 `7bfc51f` 源码树及其副本，副本中仅将 [PostgreSQL 存储](../internal/storage/postgres/store.go)换成候选版。锁连接、`pg_locks` 条件和超时保持一致。容量为正时仅预处理这一条语句。在候选版检出目录下，使用原生 PostgreSQL 夹具运行 `go test -race -count=10 -tags fons_data -run '^TestKeeperProbePlan$' ./internal/storage/postgres` 单独验证。启用预处理时，服务端报告的该语句执行次数须等于实际发起的探测数。零容量时保留直接执行。

复用 [compare_workspace.py](../tests/f3/compare_workspace.py) 中加长 HTTP 发布负载和独立[时钟、设备观测](../tests/f3/wake.py)。仅执行 PostgreSQL 配置，先按 `previous, candidate, candidate, previous` 顺序，再交换版本。每个进程须核实 21,424 次效果。在读取探测计数前开始额外计时，到取得许可时记为 `keeper_wait`，真正执行的 `QueryRow` 和 `Scan` 合计耗时记为 `keeper_io`。释放许可后再提交这两个时长。两者均包含在 `verify` 内，计算其他阶段合计时须避免重复。报告标识了源码变更和测试计时。只运行在可信检出中审阅过的代码。离线复核器仅把报告值当作数据读取。
