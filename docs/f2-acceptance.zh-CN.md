# F2 在 amd64 上的原生验收

[English](f2-acceptance.md) | 简体中文

[处理器验收](f2a-acceptance.zh-CN.md)界定了冻结的 Wasm 范围与[本地协同恢复](f2a-recovery.zh-CN.md)。[工作区](f2-workspace.zh-CN.md)可单独或同时运行 Web 和数据能力。各构建均有独立的可执行检查。修改运行时、共享导入或发布制品前请查阅 [Web v1 契约](web-v1.zh-CN.md)。

[F3 结果](f3-acceptance.zh-CN.md#results)包含这组检查的新一轮实测和从 `9b9991a` 开始的隔离升级。具体操作及何时直接切回原部署会丢失数据，见[工作区恢复指南](f3-recovery.zh-CN.md)。

<a id="native-setup"></a>

## 如何复现

使用干净的已提交检出、Go 1.26.0、Node 24 和 Python 虚拟环境。安装[校验依赖](../prototypes/f0/requirements.txt)。在 Linux amd64 上提供 Chromium 154、Redis 8.0.2 和使用私有套接字的临时 PostgreSQL 17.12 UTF-8 集群。测试账户须能创建和删除自己的数据库。验收程序会启动临时 Redis 进程，并按各 Web 工程的锁文件分别构建。结果写入检出目录之外的新目录。

```bash
python3 -m pip install -r prototypes/f0/requirements.txt
export FONS_TEST_PG="postgres:///postgres?host=$PG_SOCKET_DIR&sslmode=disable"
export FONS_TEST_REDIS_SERVER="$(command -v redis-server)"
export FONS_F2_BROWSER="$(command -v chromium)"
npm run verify:f2 -- --go "$(command -v go)" --out "$(mktemp -d)/f2"
```

先将 `PG_SOCKET_DIR` 指向运行中的测试服务器的套接字绝对目录。严禁连接业务集群。[Windows Server 2022 工作流](../.github/workflows/f2-workspace.yml)校验 PostgreSQL 二进制压缩包，创建临时回环服务，并使用原生浏览器运行 `npm run verify:f2:windows`。Redis 进程测试、竞态检查和五组负载在 Linux 上执行。默认框架与处理器回归按 [F2a 命令](f2a-acceptance.zh-CN.md)固定旧版 Host。

## 证据核对项

Linux 数据组合包含 `TestRedisApplicationLogger` 与 `TestRedisDialContext`。测试子进程在自身进程内安装计数日志器。缓存打开失败、打开成功和关闭后，无关客户端均须收到日志回调。拨号错误与日志均不得包含测试套接字名。取消或到期时拨号应保留对应的上下文状态。独立恢复与工作区程序沿用单个结构化错误和回退 SQL 时无缓存警告的核验。

| 范围 | 在 `report.json` 中核对的内容 |
| --- | --- |
| 默认与可选构建 | 默认构建的依赖清单摘要和去符号二进制摘要。独立 Web、数据及组合构建。 |
| A08 | 独立构建图和制品摘要、SDK 生命周期测试、浏览器用例及外部写入后两个视图的渲染。对照 [Web v1 锁定清单](../tests/f2/web-v1.json)。 |
| A01 与 A09 | PostgreSQL 在 P2 确认阻塞，任期与代次变化，所有权谱系不变，已提交效果只有一次，数据源隔离与重连。Linux 另查 Redis 丢回复及重启。 |
| A10 | P8 在事务中写完收件箱与业务效果后让子进程退出。核对回滚、提交后退出、重投及仅一次的业务效果。P9 核对工作进程退出和对账后的外部效果。 |
| SQL 契约 | 两种数据库均执行附件、拒绝非法更新，并在倾斜数据集上选中 `tasks_due`。核对 SQL、计划和状态迁移。 |
| A12 子集 | 按[限定负载](../tests/f2/budget.json)逐轮核对。通知延迟、保存延迟与处理器延迟分别统计。 |

## 2026-12-23 原生结果

[证据索引](evidence/f2/amd64-20261223/index.json)记录了提交 [`9b9991a`](https://github.com/molicherry/Fons/commit/9b9991a15b9d3ab7bd6f6b3341ca66763078694f)、SHA-256 摘要和 Windows 各轮历史。两个系统基于相同的 [277 个输入文件](evidence/f2/amd64-20261223/sources.json)，使用 Go 1.26.0、SQLite 3.54.1 和 PostgreSQL 17.12 构建，并运行本机 CLI 通信和浏览器。可交叉核对 [Linux 报告](evidence/f2/amd64-20261223/linux.json)、[Windows 报告](evidence/f2/amd64-20261223/windows.json)和 [Windows 工作区任务](https://github.com/molicherry/Fons/actions/runs/51425582663)。

| 目标 | 工作区 Go 测试 | 原生环境、SQL 和浏览器测试 | SDK 用例 | 三种组合的浏览器场景 |
| --- | ---: | ---: | ---: | ---: |
| Linux amd64，Chromium 154 | 92，含竞态检测 | 8 | 4 | 11 + 12 + 12 |
| Windows Server 2022 amd64，Chrome 159 | 85 | 8 | 4 | 11 + 12 + 12 |

Go 计数包含子测试，选定用例均未跳过。浏览器场景在这些测试内执行。[宿主页面](evidence/f2/amd64-20261223/web-graph.json)、[编辑器](evidence/f2/amd64-20261223/editor-graph.json)和[查看器](evidence/f2/amd64-20261223/inspector-graph.json)的构建图及制品摘要在两端一致，编辑器升级版也符合锁定值。[桌面](evidence/f2/amd64-20261223/desktop.png)与[窄屏](evidence/f2/amd64-20261223/mobile.png)截图取自 Linux PostgreSQL 组合，窄屏使用桌面 Chromium。

每个平台的三种组合分别预热一次，再测量 24 次外部 HTTP 保存。计时到两个已挂载视图均显示提交值为止。p95 上限为 2,000 毫秒，单次最慢上限为 5,000 毫秒。

| 组合 | Linux p95 / 最大值，毫秒 | Windows p95 / 最大值，毫秒 |
| --- | ---: | ---: |
| 仅 Web，SQLite | 34 / 35 | 33 / 34 |
| Web 与数据，SQLite 主库 | 35 / 46 | 33 / 63 |
| Web 与数据，PostgreSQL 主库 | 62 / 95 | 32 / 34 |

## Linux 负载

每种组合预置 10,000 条记录，输入 1 KiB，并发 1、8、32，每轮预热 32 次、测量 192 次。各并发跑三轮，五种组合共测量 8,640 次、预热 1,440 次，10,080 次均已提交。测量错误和停机后剩余工作器均为零。四种数据组合各记录 2,016 次事件效果和一次任务效果。表中列各轮最高分位数、最低吞吐和进程峰值。每种组合均满足 p95/p99 1,000/3,000 毫秒、Host 内存 256 MiB、磁盘增长 512 MiB 和停机 5,000 毫秒上限。

| 组合 | p95 / p99，毫秒 | 最低保存次数/秒 | RSS 峰值，MiB | 增长，MiB | 停机，毫秒 |
| --- | ---: | ---: | ---: | ---: | ---: |
| `web` | 156.30 / 313.86 | 224.10 | 26.72 | 10.87 | 19 |
| `sqlite-local` | 814.00 / 1119.46 | 50.35 | 27.64 | 14.64 | 10 |
| `postgres-local` | 221.53 / 349.62 | 88.34 | 22.66 | 10.99 | 8 |
| `sqlite-web` | 254.21 / 343.52 | 102.13 | 31.91 | 14.33 | 9 |
| `postgres-web` | 321.66 / 438.35 | 42.53 | 26.07 | 11.04 | 8 |

RSS 为 Host 进程的内存峰值。磁盘增长统计工作区、Redis 目录和各参与 PostgreSQL 数据库的 `pg_database_size`，不含集群共享 WAL 和无关文件。停止计时到原 Host 成功退出为止。工作器均运行在宿主进程内。四种数据组合在停机前核对已确认序号、任务效果、工作器错误、活动任务和 Redis 探测回执。

在全新检出上完成的 [Linux 独立复测](evidence/f2/amd64-20261223/linux-repeat.json)又提交了 10,080 次写入，测量错误与停机后剩余工作器均为零。五种组合的最高 p95 和 p99 分别为 499.22 和 612.35 毫秒。32 并发时，`sqlite-local` 首次三轮 p95 为 814.00、426.58 和 221.55 毫秒，复测为 499.22、281.69 和 348.31 毫秒。两次独立判定均通过。复测另有 72 次浏览器外部写入，三个组合中最高的 p95 为 47 毫秒。

## 恢复核对与方案修正

- Windows 第一次采集依赖时混入了十条模块下载消息，[失败报告](evidence/f2/amd64-20261223/workspace-windows-51410645379.json)统计为 178 行。原始 168 个包名的摘要与基线一致。现在标准错误单独记录摘要。
- 第二次 [Windows 失败](evidence/f2/amd64-20261223/workspace-windows-51411668764.json)来自 SQL/JSON 谓词的 SQLSTATE 42601，已在 PostgreSQL 14.20 复现。修正后在接管前要求 UTF-8 和 PostgreSQL 16 或更高版本。[反向探测](evidence/f2/amd64-20261223/postgres14-linux.json)返回 `UNSUPPORTED_VERSION`，public 模式保持为空。两端原生验收都用 PostgreSQL 17.12。
- 在 `24a0bd4` 上添加新夹具，复现了[五处失败](evidence/f2/amd64-20261223/boundary.json)。PostgreSQL JSONB 给合法的 65,536 字节事件、任务输入及 4,096 字节资源对象增加空格。定时模板的字符转义在两种数据库上都会放大输入。现在只对从存储读回且膨胀的字段规范解码。新请求超过上限 1 字节仍会被拒绝。两种数据库均通过重复测试和原生验收。
- PostgreSQL 接管测试通过 `pg_blocking_pids` 确认阻塞。任期从 1 增至 2，谱系不变，原写入只提交一次。4,096 行仅一条到期任务时，两个 SQL 计划均选中 `tasks_due`。每种引擎都按预期的驱动错误码拒绝五次非法写入。
- 两种数据库均在消费者完成两项写入、提交前以 86 退出，重启后两项写入均不可见。提交后以 87 退出，两项均保留。重投后仍为一条收件箱回执和一次效果。P9 使用数据库外的持久文件独立计数，查询核对和人工核对均只产生一次外部效果。人工核对必须提交明确证据。

另一次 [Linux CLI 演练](evidence/f2/amd64-20261223/cli-linux.json)使用 PostgreSQL 主库、独立 PostgreSQL 业务库和分离的 Redis 缓存与事实进程。按[工作区指南](f2-workspace.zh-CN.md)重复提交同一写入后，SQL 核对主库零条、业务库一条。切回主库后仍能查到原回执。缓存停机时查询回源 SQL。在保留完整 AOF 的情况下强制结束 Redis，旧事实写入者被拒绝。重启宿主后，必须只读核对回执并显式接管才能重新写入，事实修订号仍为 1。随后切回业务源、撤销任务授权并停机。

[指南重放](evidence/f2/amd64-20261223/guide-linux.json)覆盖了任务排队时停机。重启后同一任务在第一次尝试时完成。更新后的[指南](f2-workspace.zh-CN.md)等待任务成功和事件确认。重新执行五段 Bash 命令后，任务和事件效果各一次，活动任务与工作器错误均为零。中英文命令完全相同。[SDK 示例](web-v1.zh-CN.md)也在独立工程通过类型检查与构建。

## 默认构建与处理器回归

默认构建在 [Linux](evidence/f2/amd64-20261223/default-linux.json) 通过 306 项、[Windows](evidence/f2/amd64-20261223/default-windows.json) 通过 289 项，均包含子测试。两端处理器端到端对比的三种配置都沿用 [F1 原预算](../tests/f1/budgets.json)。[Linux 客户端样本](evidence/f2/amd64-20261223/default-linux-metrics.json)以八并发测得 p95 为 32.69 毫秒。两端不带标签的 `cmd/fons` 原生构建，其依赖清单和去符号可执行文件摘要均与 [F2a 基线](f2a-acceptance.zh-CN.md)一致。

| 构建 | Linux 包数 / 字节 | Windows 包数 / 字节 |
| --- | ---: | ---: |
| `cmd/fons` | 151 / 8,122,633 | 168 / 7,785,472 |
| `cmd/fons` + `fons_wasm` | 191 / 11,120,905 | 207 / 11,238,400 |
| 工作区 + `fons_web` | 225 / 11,542,793 | 242 / 11,670,528 |
| 工作区 + `fons_data` | 262 / 17,137,929 | 277 / 17,368,576 |
| 工作区 + 两种标签 | 286 / 18,600,201 | 301 / 18,901,504 |

包数来自 `go list -deps`。体积使用 `go build -trimpath -buildvcs=false -ldflags='-s -w'`，只计算可执行文件。浏览器资源、处理器制品和服务存储另计。处理器与 Web 构建共享文件发布代码。处理器依赖清单和线协议保持稳定，可执行文件摘要相对旧处理器基线有变化。

Linux 上[同时启用三个标签的竞态检查](evidence/f2/amd64-20261223/combined-linux.json)通过 514 项测试及子测试，覆盖共享实现和各组件包。[处理器报告](evidence/f2/amd64-20261223/processor-linux.json)中，默认 Go 客户端追加七轮的 p95 中位数为 8.41 毫秒，p99 中位数为 10.53 毫秒，最慢一轮 p95 为 48.12 毫秒。下表的端到端测量使用不同的客户端。

[Linux](evidence/f2/amd64-20261223/processor-linux.json) 和 [Windows](evidence/f2/amd64-20261223/processor-windows.json) 处理器分别通过 439 和 426 项 Go 测试及子测试，两端均完成 19 个业务场景及 14 个恢复场景。[处理器输入摘要](evidence/f2/amd64-20261223/processor-sources.json)、guest 字节、初始内存、18 份协议正例与 15 份必须拒绝的反例一致。一致快照包含 WAL 中的已提交数据和三个已登记制品，并排除孤立制品。按当前权限回退、确认丢失和旧回执重放均通过。[Windows 处理器任务](https://github.com/molicherry/Fons/actions/runs/51425582616)另测命名管道、NTFS 和独立本机账户。

每种配置每轮使用八个客户端、1 KiB 输入，预热 10 条，测量 200 条。每个 Host 产生 210 条记录和 210 条回执。每个平台九组候选负载均满足 p95 上限 250 毫秒、p99 上限 1,000 毫秒、最低吞吐每秒 20 条和进程内存上限 256 MiB，错误数为零。下表为 p95 毫秒值。

| 目标 | 内置，第 1～3 轮 | 单处理器，第 1～3 轮 | 三处理器，第 1～3 轮 |
| --- | ---: | ---: | ---: |
| Linux | 13.34 / 27.84 / 40.92 | 41.21 / 28.07 / 112.15 | 53.25 / 55.98 / 99.34 |
| Windows | 67.45 / 68.87 / 44.19 | 79.02 / 76.36 / 76.00 | 141.03 / 152.62 / 143.95 |

两端选用的历史 Host 不同。Linux 使用 `71cac1e`，Windows 使用 `f6bcafa`，摘要见[索引](evidence/f2/amd64-20261223/index.json)。验收器用各自的旧程序验证迁移、回退、回执重放和最后的处理器对照。索引还记录了两次因执行环境重启而中断的 Linux 运行，均未计入通过结果。

## Windows 尾延迟

[运行历史](evidence/f2/amd64-20261223/index.json)覆盖 F2b/F2c 开发期间全部 15 次 Windows 尝试。两次工作区验收发现采集或服务器兼容性问题，三次处理器验收超过固定的 250 毫秒 p95 上限。各次处理器验收使用相同的去符号处理器程序和默认程序。所有超标结果均保留，未在单轮内重试请求或用平均值抵消失败。

| 较早的处理器验收 | 三插件链 p95，毫秒 | 结果 |
| --- | ---: | --- |
| [51410645389](evidence/f2/amd64-20261223/processor-windows-51410645389-1.json) | 358.76 | 未通过 |
| [51417161837](evidence/f2/amd64-20261223/processor-windows-51417161837-1.json) | 728.00 | 未通过 |
| [51418926925 首次](evidence/f2/amd64-20261223/processor-windows-51418926925-1.json) | 373.07 | 未通过 |
| [51418926925 新运行机](evidence/f2/amd64-20261223/processor-windows-51418926925-2.json) | 98.59 / 99.54 / 101.13 | 三轮均通过 |
| [51422647196](evidence/f2/amd64-20261223/processor-windows-51422647196-1.json) | 153.71 / 151.88 / 154.54 | 三轮均通过 |

51418926925 首次运行的最后 80 条完成耗时 2,578 毫秒，复测为 718～767 毫秒。首次 Host 消耗 4.38 CPU 秒，其他系统工作估计消耗 2.61 CPU 秒。复测时两者分别为 2.89～3.03 与 0.20～0.38 CPU 秒。系统繁忙时间减去宿主 CPU 用时还包含客户端开销。这些观测定位了延迟发生的时段，原因仍未确定。

候选三轮后，验收器用同一默认程序和固定摘要的旧处理器 Host 另跑对照。`24a0bd4` 的附加默认样本 p95 达 576.41 毫秒，其中管道响应阶段 p95 为 576.15 毫秒。旧版单处理器达到 1,054.84 毫秒。`9b9991a` 的旧版三插件链达到 258.11 毫秒。上述对照均超过同一上限。共享运行机的尾延迟风险仍须在受控负载下复核。这些结果只作为本地回归依据。

## 支持边界

F2a 恢复命令覆盖单一 SQLite 部署及其 Wasm 清单。工作区使用内置转换和独立存储，Web 回退改变已选制品并保留业务数据。扩大支持范围前，F3 仍须验证完整多存储恢复和升级矩阵、ARM64 原生环境、断电与长期运行。当前 Redis 事实要求维护窗口和完整的单节点存储。Windows Redis、自动故障转移和不可信浏览器插件隔离不在本组合范围内。

## 离线核对已保存的证据

在仓库根目录使用包含 `9b9991a` 历史的检出。以下命令按索引核对 27 个证据文件，再从实测 Git 提交读取去重后的 285 个输入。后续文档提交更新了 DATA-11 的状态段，报告中的规格摘要对应实测时的原文。此处检查文件完整性。复现实测结果需运行上文的原生验收。

```bash
python3 - <<'PY'
import hashlib, json, subprocess
from pathlib import Path

root = Path("docs/evidence/f2/amd64-20261223")
index = json.loads((root / "index.json").read_bytes())
rev = index["tested_commit"]
if rev != "9b9991a15b9d3ab7bd6f6b3341ca66763078694f" or len(index["evidence"]) != 27:
    raise SystemExit("Unexpected index")
inputs = {}
for name, meta in index["evidence"].items():
    data = (root / name).read_bytes()
    if len(data) != meta["bytes"] or hashlib.sha256(data).hexdigest() != meta["sha256"]:
        raise SystemExit(name)
    if name in ("sources.json", "processor-sources.json"):
        hashes = json.loads(data)
    elif name in ("default-linux.json", "default-windows.json"):
        hashes = json.loads(data)["sources"]
    elif name in ("linux.json", "linux-repeat.json", "windows.json"):
        hashes = {"docs/" + k: v for k, v in json.loads(data)["specifications"].items()}
    else:
        continue
    for path, digest in hashes.items():
        if inputs.setdefault(path, digest) != digest:
            raise SystemExit("Conflicting digests for " + path)
if len(inputs) != 285:
    raise SystemExit("Unexpected input count")
for path, digest in inputs.items():
    data = subprocess.check_output(["git", "cat-file", "blob", rev + ":" + path])
    if hashlib.sha256(data).hexdigest() != digest:
        raise SystemExit(path)
print("Verified", len(index["evidence"]), "files and", len(inputs), "inputs")
PY
```
