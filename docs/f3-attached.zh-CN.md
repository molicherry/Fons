# F3 按实际业务库选择写入方案的 amd64 验收

[English](f3-attached.md) | 简体中文

**[`68dabfc`](https://github.com/molicherry/Fons/commit/68dabfc12f7382daa72334c3b805b9c1ee97c842)** 在 Linux amd64 通过 [E01～E08](#external-app)，在 Linux 和 Windows Server 2022 amd64 通过[原生验收](#native)。两个平台各自的默认 CLI 保持逐字节一致。独立应用可使用 [Go 装配预览](go-preview.zh-CN.md)和本机 SQLite。Windows 覆盖内嵌冒烟测试，Linux 完成全部应用配对与延长负载。

在 SQLite 控制库挂接 PostgreSQL 业务库的 32 并发测试中，相对 `386a352`，吞吐从每秒 534.33 次提高至 594.62 次，批次 p99 中位数从 71.10 降至 64.34 毫秒。[两组 HTTP 对照](#http-native)保留慢批次，包括八并发下 809.63 毫秒的批次 p99。[纯 Web SQLite](#web-sqlite) 相对 `a828c09` 的吞吐中位数提高 90.4%，固定时长内更稳定，固定工作量的批速率仍有更大波动。另见[独立应用负载](#app-load)、[Windows 存储条件](#systems)及[离线复核](#verify-app)。

`6a9c11b` 的[预检](evidence/f3/amd64-attached-20261227/diagnostics/6a9c11b-preflight.json)通过了两平台标准原生验收、笔记应用及竞态检测。其联合复核函数会在赋值前读取同名局部变量，且该轮没有延长测量。修正[复核器](../scripts/review-f3.py)和 Windows 路径筛选后，两平台都重跑了标准验收。各平台的四个 F2 程序均与预检一致。下述测量和完整的用例索引只采用集成修订的结果。

<a id="writes"></a>

## 写入路径改动

控制库使用 SQLite 时，业务记录可能保存在挂接的 PostgreSQL 库。先前按控制库驱动选择方案，漏掉了这一条路径。[两种顺序的对照](f3-application.zh-CN.md#attached)支持同时采用两项 PostgreSQL 优化。[工作区](../internal/workspace/records.go)现在每次调用都按实际承载记录的库选择写入方案、回执查询和发布并发限制。[回放测试](../internal/workspace/operation_replay_test.go)在两种原生系统上覆盖三种绑定，包括此前遗漏的组合。

对新命令，[一次查询](../internal/workspace/window_probe.go)同时确认回执缺失并读取重试窗口，结果只在同一事务内复用。可能是重放时仍读取不可变回执。[内置整行替换](../examples/headless/replacement.go)根据校验过的输入生成新值，在写入时通过唯一键插入或修订号条件更新校验前置条件。依赖旧状态计算的命令继续校验其读取。两个有序发布名额、事务边界和持久性设置保持不变。

<a id="http-native"></a>

### 完整数据构建的 HTTP 写入

两种配置均在 PostgreSQL 存储业务记录。首列是控制库。[对照程序](../tests/f3/compare_data.py)直接复用未插桩的 F2 `TestNativeSmoke`，校验各版本的程序、预算与 Web 制品摘要。两轮对照共用同一客户端。每轮先运行四个校准进程，再遍历四种组合的全部排列，每次使用新库。100 个进程各预置 10,000 行，每个并发度执行三轮，每轮预热 32 次并计时写入 192 次。每组对照核对了含预热和校准的 201,600 次写入及其事件。各表取 165,888 次计时调用。

成对数字按基准 / 候选排列。每行每侧均为 72 个等量批次。速率为总调用数除以批次总耗时。速率 p05 是批速率的第五百分位。CV 是总体标准差除以均值。进程内 CV 是 24 个进程各自 CV 的中位数。p99 两列取**各批次** p99 的中位数和最差值，单位为毫秒。慢批次按 p99 ≥100 毫秒统计，括号内为 ≥250 毫秒的批数。末列分别表示 24 对中速率提高 / p99 中位数下降 / CV 下降的对数。

**[与 `386a352` 对照](evidence/f3/amd64-attached-20261227/diagnostics/full-http-application.json)**。这组用于观察挂接业务库的改动。PostgreSQL 主库沿用原方案，可用来观察重复运行之间的波动。

| 控制库 | 并发 | 次/秒 | 速率 p05 | 速率 CV | 进程内 CV | p99 中位数 | 最差 p99 | 慢批次 | 改善对数 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| SQLite | 1 | 238.81 / 284.14 | 196.91 / 239.76 | 10.38% / 10.40% | 6.55% / 7.82% | 9.88 / 7.94 | 52.41 / 60.28 | 0 (0) / 0 (0) | 22 / 19 / 10 |
| SQLite | 8 | 514.95 / 557.61 | 441.00 / 468.19 | 9.23% / 11.67% | 5.46% / 4.05% | 23.28 / 20.29 | 75.35 / 809.63 | 0 (0) / 1 (1) | 20 / 20 / 15 |
| SQLite | 32 | 534.33 / 594.62 | 438.95 / 504.38 | 8.57% / 7.00% | 3.33% / 4.08% | 71.10 / 64.34 | 149.37 / 123.73 | 4 (0) / 4 (0) | 24 / 23 / 9 |
| PostgreSQL | 1 | 222.70 / 219.79 | 192.74 / 185.28 | 8.76% / 8.72% | 5.32% / 6.27% | 9.88 / 9.90 | 40.20 / 44.28 | 0 (0) / 0 (0) | 12 / 11 / 9 |
| PostgreSQL | 8 | 508.78 / 515.05 | 422.06 / 415.21 | 8.53% / 8.30% | 6.11% / 5.62% | 22.69 / 23.01 | 90.87 / 78.60 | 0 (0) / 0 (0) | 16 / 12 / 15 |
| PostgreSQL | 32 | 515.91 / 526.26 | 407.62 / 467.80 | 9.41% / 6.30% | 3.65% / 2.78% | 72.88 / 73.32 | 156.47 / 135.29 | 8 (0) / 2 (0) | 13 / 12 / 13 |

SQLite 控制库下的 32 并发测试中，挂接路径改动让 24 对的速率和 23 对的 p99 中位数改善。配对速率增幅中位数为 9.55%。两侧均沿用原方案的 PostgreSQL 主库为 0.37%。挂接路径的总体速率 CV 从 8.57% 降至 7.00%，进程内 CV 中位数从 3.33% 升至 4.08%。八并发下，第 21 个实测排列中有一批 p99 达到 809.63 毫秒，p50 为 14.18 毫秒，p95 为 285.78 毫秒。后两批 p99 为 55.88 和 22.67 毫秒。程序完成 2,016 笔提交，排空任务并在 11 毫秒内停机。各项统计保留该异常值。

**[与 `a828c09` 对照](evidence/f3/amd64-attached-20261227/diagnostics/full-http-recovery.json)**。这组包含恢复基准之后的全部写入改动。

| 控制库 | 并发 | 次/秒 | 速率 p05 | 速率 CV | 进程内 CV | p99 中位数 | 最差 p99 | 慢批次 | 改善对数 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| SQLite | 1 | 238.67 / 284.04 | 180.75 / 231.90 | 13.69% / 10.87% | 7.04% / 6.05% | 9.34 / 8.94 | 60.03 / 39.93 | 0 (0) / 0 (0) | 22 / 14 / 12 |
| SQLite | 8 | 512.62 / 590.63 | 371.73 / 487.47 | 13.25% / 10.58% | 4.73% / 4.67% | 22.31 / 20.13 | 147.80 / 55.81 | 3 (0) / 0 (0) | 21 / 19 / 11 |
| SQLite | 32 | 547.99 / 610.06 | 475.99 / 523.47 | 8.82% / 7.72% | 3.70% / 3.56% | 71.60 / 64.83 | 122.05 / 117.96 | 2 (0) / 1 (0) | 19 / 20 / 10 |
| PostgreSQL | 1 | 186.72 / 221.97 | 151.82 / 192.95 | 11.41% / 9.72% | 6.80% / 5.75% | 14.30 / 11.22 | 107.47 / 92.03 | 1 (0) / 0 (0) | 23 / 17 / 13 |
| PostgreSQL | 8 | 477.12 / 518.14 | 388.41 / 445.84 | 9.22% / 11.68% | 4.35% / 4.67% | 25.18 / 23.32 | 104.98 / 229.22 | 1 (0) / 1 (0) | 22 / 15 / 11 |
| PostgreSQL | 32 | 495.10 / 542.26 | 412.22 / 423.52 | 8.82% / 10.34% | 4.28% / 4.05% | 80.75 / 71.88 | 185.98 / 305.63 | 6 (0) / 2 (1) | 21 / 19 / 16 |

32 并发时，SQLite 和 PostgreSQL 控制库的配对速率增幅中位数分别为 11.70% 和 10.27%。PostgreSQL 主库 p99 达到 100 毫秒的批次从六批减至两批，其中一批升至 305.63 毫秒，p95 为 280.00 毫秒。中位数降低后仍有长停顿，PostgreSQL 在八并发和 32 并发的速率 CV 均上升。

<a id="external-clock"></a>

### 核对 HTTP 长尾异常

[已去除环境信息的 PostgreSQL 日志时间](evidence/f3/amd64-attached-20261227/diagnostics/http-checkpoints.json)覆盖两次原对照的 200 个客户端进程。每个进程的时间区间内都有一次强制检查点。从进程结束时间减去后续各实测批次的耗时之和，即得到慢批次最晚可能结束的时间。按同一 UTC 时钟计算，检查点开始时距 305.63 毫秒和 809.63 毫秒的慢批次结束分别至少已有 431.02 和 1,756.10 毫秒。这两次收尾检查点无法造成此前的等待。日志无法区分尖峰期间的其他 IO 或客户端调度耗时。

[首版观测程序](evidence/f3/amd64-attached-20261227/diagnostics/wait-observer.go.txt)匹配 PostgreSQL 17 IO 事件时大小写有误，将 `WalSync` 和 `WalWrite` 计入了其他 IO，采集后无法拆分。[原启动程序](evidence/f3/amd64-attached-20261227/diagnostics/study-external.py.txt)、[校准](evidence/f3/amd64-attached-20261227/diagnostics/http-observation-calibration.json)、[正序](evidence/f3/amd64-attached-20261227/diagnostics/http-observation-forward.json)及[反序](evidence/f3/amd64-attached-20261227/diagnostics/http-observation-reverse.json)保留了全部 204 个进程，均满足 F2 预算。挂接库在八并发下，常规组和观测组各有一批 p99 达到 178.93 和 280.30 毫秒。32 并发常规组连续两批达到 402.86 和 579.49 毫秒。这些计时结果均不依赖 IO 分类。

下述复测中，观测程序先通过 `pg_catalog.pg_wait_events` 核对 IO、锁及轻量锁的事件名，确认测试服务器已启用 fsync 和同步提交，使用 fdatasync。下表仅统计修正后的复测。发布和 F2 平台验收结果独立于这两轮试验。

另行对照保持候选 Host 和 F2 客户端逐字节不变，复用两种 HTTP 配置，各自预置 10,000 行。[准备检查](evidence/f3/amd64-attached-20261227/diagnostics/http-observation-pg17-calibration.json)完成后，按[正序](evidence/f3/amd64-attached-20261227/diagnostics/http-observation-pg17-forward.json)及[反序](evidence/f3/amd64-attached-20261227/diagnostics/http-observation-pg17-reverse.json)交替安排两种配置与是否开启独立观测的组合。每个顺序先校准四个进程，再运行 24 组，每组四个。表格排除校准和预热。两侧均保留原性能预算和事件排空检查。

两种模式都记录已有详细输出的到达时间。观测侧还采集 [Linux 唤醒间隙、CPU 配额及磁盘计数](../tests/f3/wake.py)，通过一条只读 PostgreSQL 连接，每 10 毫秒采样测试会话的等待数量。观测器只导出汇总计数。[采样器](evidence/f3/amd64-attached-20261227/diagnostics/wait-pg17.go.txt)和[启动程序](evidence/f3/amd64-attached-20261227/diagnostics/study-pg17.py.txt)为临时程序的纯文本存档。发布程序及离线检查均不执行这两个文件。

204 个进程均通过，计入统计的 192 个进程共 1,728 批、331,776 次计时调用。每对数字按同一程序的常规运行 / 额外观测排列，每行每侧 144 批。速率变化包含观测开销和轮间波动。延迟单位为毫秒。末两列分别统计 p99 ≥100 毫秒的批数及输出到达间隔与客户端计时相差超过 5 毫秒的批数。

| 控制库 | 并发 | 次/秒 | 速率变化 | 速率 CV | p99 中位数 | 最差 p99 | 慢批次 | 时差超限 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| SQLite | 1 | 270.83 / 276.78 | +2.20% | 13.46% / 10.78% | 8.14 / 8.00 | 50.87 / 40.54 | 0 / 0 | 0 / 0 |
| SQLite | 8 | 558.21 / 553.54 | -0.84% | 11.57% / 11.38% | 21.29 / 21.52 | 51.63 / 82.92 | 0 / 0 | 0 / 0 |
| SQLite | 32 | 560.42 / 557.11 | -0.59% | 12.01% / 10.46% | 67.20 / 67.78 | 165.44 / 122.67 | 16 / 6 | 1 / 0 |
| PostgreSQL | 1 | 210.66 / 208.40 | -1.08% | 12.03% / 10.96% | 11.23 / 10.72 | 71.35 / 46.96 | 0 / 0 | 0 / 0 |
| PostgreSQL | 8 | 485.05 / 491.90 | +1.41% | 13.67% / 11.10% | 24.21 / 23.53 | 281.81 / 82.32 | 3 / 0 | 0 / 1 |
| PostgreSQL | 32 | 516.51 / 494.82 | -4.20% | 11.60% / 12.14% | 73.35 / 75.86 | 197.92 / 171.02 | 13 / 16 | 0 / 0 |

全部批次均计入性能结果。下表使用 864 个额外观测批次中通过时钟检查的 863 批。每个数字表示至少出现一次对应观测的批次数。PostgreSQL 样本须完整落在收到预热和计时结果的时刻之间。事务 ID 是普通锁的子集，WALWrite 是轻量锁或缓冲区固定等待中的 WAL 写锁。慢采样指观测查询自身耗时至少 10 毫秒。

| p99（毫秒） | 批数 | WalSync | WalWrite | 其他 IO | 锁 | 事务 ID | 轻量锁或缓冲区固定 | WALWrite | 慢采样 | 唤醒间隙 | 磁盘 | CPU 配额 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| ≥100 | 22 | 22 | 11 | 10 | 22 | 22 | 22 | 22 | 4 | 8 | 10 | 0 |
| <100 | 841 | 841 | 244 | 278 | 552 | 552 | 800 | 794 | 96 | 90 | 139 | 0 |

Linux 计数区间只需与批次交叠。唤醒间隙至少为 10 毫秒。磁盘活动指累计写入时间增加至少 20 毫秒或刷新时间增加至少 10 毫秒。CPU 配额列表示发生了限流增量。计数来自系统或进程组，较长批次也更容易遇到采样。各列可能重叠，不能单凭这些计数判断单次请求的成因。

额外观测组中，p99 ≥100 毫秒的批次全部出现在 32 并发。每个通过时钟检查的批次都有 `WalSync`，仅凭它出现过无法区分慢批次。下表只看 32 并发，统计至少有一个活跃测试会话处于相应等待的 PostgreSQL 样本占比。分母为该行所有样本，包含没有活跃会话的样本。

| 控制库 | p99（毫秒） | 批数 | 样本数 | WalSync | 事务 ID | WAL 写锁 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| SQLite | <100 | 138 | 4,665 | 41.52% | 22.19% | 8.94% |
| SQLite | ≥100 | 6 | 283 | 51.94% | 25.80% | 13.43% |
| PostgreSQL | <100 | 128 | 4,728 | 41.52% | 15.65% | 10.34% |
| PostgreSQL | ≥100 | 16 | 851 | 49.82% | 23.74% | 18.92% |

两种配置的慢批次中，WAL 同步和 WAL 写锁等待的采样占比均升高。样本反映的是整个测试库的情况，无法给出单次请求的实际等待时长。保留两个发布名额和原持久化设置。观测也影响计时，实测速率差异从 −4.20% 到 +2.20%。

挂接库八并发没有复现 809.63 毫秒的 p99。修正分类后的 288 个计时批次中，最差 p99 为 82.92 毫秒。PostgreSQL 主库在八并发常规组仍有一批达 281.81 毫秒。这两次尖峰都没有同期的外部观测。本次数据不能确定其成因，也不能作为未来延迟上限。

### 带阶段计时的 A12

[原顺序](evidence/f3/amd64-attached-20261227/diagnostics/http.json)和[反向顺序](evidence/f3/amd64-attached-20261227/diagnostics/http-inverted.json)在两侧都使用临时探针。[汇总](evidence/f3/amd64-attached-20261227/diagnostics/writes.json)覆盖三个并发度。下表取 32 并发，每行四个进程、96 个批次。延迟单位为毫秒。末三列来自最差批次 p99 对应的那次请求。等待期间可能有其他写入占用发布名额。无法据此为未插桩测试中的个别停顿归因。

| 控制库 | 程序 | 次/秒 | 速率 CV | p99 中位数 | 最差 p99 | 发布等待 | COMMIT | 序列分配 |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| SQLite | `a828c09` | 589.92 | 6.30% | 65.85 | 89.15 | 80.81 | 1.02 | 0.44 |
| SQLite | `68dabfc` | 623.95 | 8.78% | 61.36 | 106.51 | 100.91 | 0.78 | 1.58 |
| PostgreSQL | `a828c09` | 481.82 | 13.21% | 76.65 | 355.02 | 330.11 | 14.65 | 0.14 |
| PostgreSQL | `68dabfc` | 555.81 | 9.22% | 68.67 | 250.80 | 243.30 | 0.57 | 2.73 |

PostgreSQL 主库最差批次 p99 从 355.02 降至 250.80 毫秒。挂接 PostgreSQL 的最差批次 p99 从 89.15 升至 106.51 毫秒。后一次请求等待发布名额用了 100.91 毫秒，自身 SQL COMMIT 用了 0.78 毫秒。不能从它的等待时间推断其他写入者的 COMMIT 用时。

在 `clock.stages` 中按 `c32`、阶段 `publish_wait` 和耗时 ≥100,000,000 纳秒筛选发布准入长等待。合并两个顺序，PostgreSQL 主库的此类等待从 403 次减至 140 次，挂接路径两侧各一次。主库这 140 次中，有 112 次等待与单个发布者占用名额的时间重叠过半，59 次与单次 COMMIT 重叠过半。类别有交集。未观察到覆盖一半等待的 CPU 配额限流区间。

<a id="web-sqlite"></a>

### 纯 Web 的 SQLite

[写入器](../internal/storage/sqlite/record_writes.go)让同一 SQLite 槽位上已排队的内置替换最多六笔共享一次 FULL 提交，每笔有独立保存点。没有定时凑批，也不新增工作线程。提交结果不明时队列停止。[已有中断用例](../internal/workspace/web_writer_test.go)分别在共享 COMMIT 前后终止进程。独立 Go 应用和数据构建各自保留原事务路径。

在[校准](evidence/f3/amd64-attached-20261227/diagnostics/web-calibration.json)后，[第一轮](evidence/f3/amd64-attached-20261227/diagnostics/web-series-1.json)和[第二轮](evidence/f3/amd64-attached-20261227/diagnostics/web-series-2.json)各运行 12 对进程并交替顺序。32 并发下每侧两轮共实测 442,368 次。速率取进程中位数，延迟将单次调用合并后取分位数，单位为毫秒。后一张表按 `a828c09` / 候选排列，分别列出固定批次和完整时间窗口。各进程末尾不完整的窗口不计入 CV。

| 程序 | 每秒调用中位数 | p95 | p99 | p99.9 | 最大值 | ≥100 毫秒 | 低于每秒 800 次的批次 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `a828c09` | 1,057.81 | 40.69 | 56.38 | 127.16 | 703.08 | 793 | 62 |
| `68dabfc` | 2,014.26 | 23.09 | 31.23 | 81.68 | 225.65 | 272 | 5 |

| 采样单位 | 样本数 | 速率 p05 | 总体 CV | 进程内 CV |
| --- | ---: | ---: | ---: | ---: |
| 192 次调用 | 2,304 / 2,304 | 849.55 / 1,613.48 | 11.87% / 12.42% | 10.67% / 11.14% |
| 100 毫秒 | 4,178 / 2,197 | 760.00 / 1,510.00 | 16.56% / 15.12% | 14.63% / 12.13% |
| 500 毫秒 | 827 / 429 | 834.00 / 1,660.00 | 11.14% / 9.71% | 8.64% / 6.94% |
| 1000 毫秒 | 408 / 209 | 894.00 / 1,722.00 | 8.99% / 7.86% | 6.01% / 4.64% |

候选在全部 24 对中都提高了吞吐并降低了 p99。进程速率中位数上升 90.4%。合并 p99 下降 44.6%，p99.9 从 127.16 降至 81.68 毫秒。达到 100 毫秒的调用由 793 减至 272。三种固定时长下的总体与进程内 CV 均降低。按一秒统计，24 对进程中有 18 对的 CV 下降。

以 192 次调用为一批，批耗时标准差从 31.83 降至 17.41 毫秒，较慢批次的速率也提高了。批速率的相对波动有所增加，只有 11 对的 CV 改善。等长的停顿在更短的批次中占比更高。[前两组测量](f3-application.zh-CN.md#writes)也显示固定时长与固定工作量的结论有差别。测试未给出响应时间上界。

<a id="external-app"></a>

## Linux amd64 独立应用

[E01–E08](acceptance-spec.zh-CN.md#external) 全部通过，含两项按能力必测的场景。[应用报告](evidence/f3/amd64-attached-20261227/linux/application.json)记录独立应用的观测。[用例索引](evidence/f3/amd64-attached-20261227/diagnostics/consumer-reuse.json)把 43 处引用对应到 32 个不同的 A 用例，核对原生报告字段和[联合竞态检测](evidence/f3/amd64-attached-20261227/diagnostics/linux-combined-race.json)中的 78 项具名测试。A04-03 覆盖本机凭据过期。A09 多数据源和 A10 事件、任务仍由工作区验收。笔记应用没有声明后台任务或分布式写入能力。

| 编号 | 笔记应用补充的观测 | 报告字段 |
| --- | --- | --- |
| E01 | 在干净目录用独立模块注册 `catalog` 和 `notes`，依赖先启动，写入后逆序停止，重开并升级。 | `builds`, `tests.race.TestIndependentHosts` |
| E02 | 2,304 次调用、432 次读、1,872 条回执、5,904 行，负载错误为零。占满 32 个名额后下一次请求在 7 微秒内被拒绝，释放后再试成功。 | `workload`, `samples`, `tests.pressure` |
| E03 | 应用定义修订表、查询、索引、迁移和清理命令。裁剪后另一所有者的标签与原始回执保持不变。 | `upgrade`, `workload.final` |
| E04 | 应用自行认证逐行 JSON 请求、判断权限，并检查取消、期限、规划中撤权及过期。已撤销的浏览器凭据返回 HTTP 401。 | `tests.race.TestIndependentIngress`, `presentation.clients` |
| E05 | 两个内嵌 Host 的同名数据相互隔离。一侧进程恢复修订 1 时另一侧已到修订 2。两个 Web 进程均拒绝对方会话。 | `tests.race.TestIndependentHosts`, `peers`, `presentation` |
| E06 | 无界面构建可独立运行。Web 构建中 CLI 和 Chromium 内的 React 编辑器交替写入，核对四个修订和相同的回执。 | `builds.32.profiles`, `presentation` |
| E07 | 默认 CLI 与基准一致。两种空闲笔记应用都没有监听、插件文件或常驻模块任务。 | `default`, `idle`, `builds.32.profiles` |
| E08 | 六种应用与 SDK 组合，编辑器 1.0.0 和 1.1.0，拒绝 React 18.3.1，两次离线升级、中断及回退。 | `builds`, `upgrade`, `presentation` |

### 公开装配与离线升级

[example.net/notebook](../examples/notebook/go.mod) 只从 Fons 导入 [sdk/go](../sdk/go/module.go) 和 [sdk/host](../sdk/host/host.go)。[构建器](../tests/f3/notebook_build.py)去掉开发用的本地替换，隔离模块缓存并核对锁文件。[离线示例](go-preview.zh-CN.md)复现的无界面程序摘要为 `182ef796570c78f076b7e8b8bde2bb8913c06ee40bb1c029aa42991285fd1b33`。本次验证使用受信任的 Go 模块，每个 Host 占用一个本机 SQLite 槽位。SDK 分发和 API 冻结仍属 F4。

配对首位表示应用 1（`4eb3179`）、2（`fb0f0cd`）或 3（`68dabfc`）。末位表示 SDK 1（`4eb3179`）或 2（`68dabfc`）。后者继续实现 `go/preview.2`。导出源码与 `fb0f0cd` 不同，因此固定为 `v0.0.0-20261226223836-68dabfc12f73`，zip 的 SHA-256 为 `d6e9da36679e24b55d4df353d478fb921dba43f658697d90233a0ba3ada2a490`。[复核器](../tests/f3/review_notebook.py)重建两份导出，校验两种 Go 校验和及每份消费方锁文件。配对 12 写入后重开，21 和 31 在建库前拒绝旧 SDK。

[升级流程](../tests/f3/notebook_checks.py)在停机副本上执行 11 → 22 → 32。每步都在迁移后中断第二个模块的选择。两项选择均未改变，旧程序拒绝已迁移库，新程序可续升。六种拒绝场景覆盖程序摘要、迁移校验和、契约、重试窗口、绑定及跳级。修订 3 删除冗余的正文索引。裁掉两行后保留五条回执，四个原始结果仍能重放。两次回退均以对应程序重开未改动的副本。副本之后的写入需要单独对账。

<a id="app-idle"></a>

### 默认构建和空闲开销

在 Go 1.26.0 下，[默认 CLI](evidence/f3/amd64-attached-20261227/linux/f2a.json) 仍为 8,122,633 字节、151 个包，SHA-256 为 `dc90f4729e632f45e421aeaa328da3bb80480eb7797e3cec66daa2456014000f`，与 `a828c09` 逐字节一致。表中单独列出笔记应用。两种构建都不含 PostgreSQL、Redis、工作区和 Wasm 引擎。无界面构建还排除了 HTTP 和 Web 管理器。已编译但未启用的 Web 适配器仍会占用程序空间和常驻内存。

| 构建 | 字节 | 包数 | RSS，KiB | 句柄 | 线程 | CPU 毫秒 | 磁盘字节 | 就绪时协程数 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| headless | 7,602,441 | 151 | 9,796 | 9 | 7 | 0.00 | 0 | 3 / 3 / 3 |
| web | 11,571,465 | 225 | 12,476 | 9 | 7 | 10.00 | 0 | 3 / 3 / 3 |

每个构建启动三个新进程，各在五秒内采集 11 个样本。RSS、句柄、线程和 CPU 取各进程最大值。磁盘字节为读写计数之和。六个进程均有四个数据库相关句柄、零个套接字，输入结束时有两个协程。就绪瞬间可能还有短暂的 SQL 辅助协程。

<a id="app-load"></a>

### 应用负载与背压

[TestIndependentLoad](../examples/notebook/load_test.go) 每种负载运行三轮，每轮 192 次调用，正文 1,024 字节，使用 SQLite FULL。批量写入一次原子提交八条，混合负载每四次有三次读。写入延迟从分配操作 ID 后开始，速率计入分配耗时。每轮要求每秒至少 30 次、p99 低于 2 秒且无意外错误。[独立故障用例](../examples/notebook/notebook_test.go)在批次第二项触发冲突，既无部分写入也无回执。补齐前置条件后，同一 ID 成功执行且重放一致，改动输入时返回冲突。

| 负载 | 并发 | 次/秒 | 速率 CV | p99 毫秒 | 最大毫秒数 |
| --- | ---: | ---: | ---: | ---: | ---: |
| 单条事务 | 1 | 571.36 / 688.61 / 667.96 | 7.95% | 4.26 / 3.11 / 4.08 | 4.41 |
| 批量写入 | 8 | 518.45 / 267.82 / 465.36 | 25.85% | 21.16 / 249.85 / 23.54 | 250.19 |
| 读写混合 | 8 | 3,524.03 / 3,159.98 / 2,376.83 | 15.85% | 10.69 / 12.25 / 19.48 | 19.57 |
| 突发流量 | 32 | 839.14 / 927.26 / 798.42 | 6.29% | 46.30 / 39.18 / 45.75 | 49.28 |

[重复对照](evidence/f3/amd64-attached-20261227/diagnostics/application-repeats.json)复用同一负载测试。四个兼容配对分别校准一次，再按 24 种排列各跑一次。100 个新库全部对账。扣除校准后每行 72 轮、13,824 次调用。分位数由单次调用合并计算，CV 取各轮速率。末列为耗时至少 100 毫秒的调用数。

| 配对 | 负载 | 每秒调用中位数 | 速率 p05 | 速率 CV | 进程内 CV | p99 / p99.9 / 最大值，毫秒 | ≥100 毫秒 |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 11 | 单条事务 | 701.07 | 529.17 | 13.62% | 9.17% | 3.75 / 9.82 / 80.65 | 0 |
| 11 | 批量写入 | 544.58 | 404.56 | 9.43% | 3.76% | 30.78 / 102.01 / 150.55 | 18 |
| 11 | 读写混合 | 3,561.81 | 1,092.93 | 26.50% | 6.61% | 16.23 / 103.07 / 384.57 | 20 |
| 11 | 突发流量 | 975.44 | 766.67 | 11.86% | 6.17% | 50.45 / 148.02 / 154.75 | 37 |
| 12 | 单条事务 | 704.68 | 423.02 | 18.28% | 9.70% | 4.08 / 39.20 / 361.33 | 7 |
| 12 | 批量写入 | 536.89 | 366.33 | 13.71% | 7.29% | 41.82 / 152.56 / 222.01 | 36 |
| 12 | 读写混合 | 3,441.22 | 1,857.58 | 21.08% | 8.22% | 16.62 / 74.22 / 162.29 | 7 |
| 12 | 突发流量 | 1,035.54 | 741.34 | 12.72% | 7.51% | 45.47 / 73.21 / 87.89 | 0 |
| 22 | 单条事务 | 656.30 | 411.00 | 17.73% | 9.35% | 5.05 / 17.44 / 95.88 | 0 |
| 22 | 批量写入 | 427.76 | 279.82 | 13.95% | 4.64% | 47.66 / 161.11 / 171.70 | 22 |
| 22 | 读写混合 | 3,055.18 | 2,042.20 | 15.97% | 8.27% | 17.83 / 28.78 / 49.85 | 0 |
| 22 | 突发流量 | 892.27 | 735.20 | 11.29% | 5.23% | 44.73 / 101.60 / 130.74 | 15 |
| 32 | 单条事务 | 709.44 | 471.73 | 17.40% | 9.22% | 5.12 / 23.03 / 60.63 | 0 |
| 32 | 批量写入 | 534.46 | 345.03 | 14.27% | 4.48% | 38.26 / 125.55 / 152.94 | 32 |
| 32 | 读写混合 | 3,609.70 | 1,650.33 | 20.45% | 6.63% | 15.71 / 87.26 / 125.14 | 6 |
| 32 | 突发流量 | 983.62 | 581.36 | 15.17% | 7.20% | 46.44 / 198.93 / 216.62 | 40 |

首次应用测试的批量写入第二轮 p99 达到 249.85 毫秒，保留在原表中。在同一 SDK 下，应用 2 升至 3 后，批量写入速率中位数从每秒 427.76 提高至 534.46 次，合并 p99 从 47.66 降至 38.26 毫秒。改动依据见[早期索引实验](f3-application.zh-CN.md#app-index)。批速率 CV 仍从 13.95% 上升至 14.27%。突发负载 p99 从 44.73 升至 46.44 毫秒，速率 CV 从 11.29% 升至 15.17%。各项均达到负载预算，改善程度取决于负载类型。

[分段计时](evidence/f3/amd64-attached-20261227/diagnostics/application-phases.json)使用配对 32 的原程序及临时计时构建。校准一对，再交替顺序测量 12 对。26 个库全部对账。首个 p99 列含读请求，后续列只统计计时版写入。慢写入以 100 毫秒为下限。当排队或与其他提交的重叠占调用耗时至少一半时计数。与前一写入 COMMIT 重叠的时间已包含在排队时间内。耗时单位为毫秒。

| 负载 | 原版 / 计时版 p99 | 写入 | 排队 p99 | COMMIT p99 | 慢写入 | 主要在排队 | 主要等其他提交 | 最慢写入 / 其排队时间 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 单条事务 | 3.44 / 4.38 | 6,912 | 0.001 | 2.396 | 0 | 0 | 0 | 70.90 / 0.00 |
| 批量写入 | 30.72 / 24.87 | 6,912 | 20.848 | 4.072 | 8 | 8 | 0 | 181.41 / 155.57 |
| 读写混合 | 9.94 / 10.89 | 1,728 | 11.942 | 2.023 | 0 | 0 | 0 | 23.64 / 13.94 |
| 突发流量 | 41.64 / 36.80 | 6,912 | 33.758 | 2.361 | 0 | 0 | 0 | 92.07 / 90.71 |

八次超过 100 毫秒的计时写入都来自同一轮八并发批量请求（`iteration=2`、`round=1`）。最慢一次耗时 181.41 毫秒，其中 155.57 毫秒在写入队列等待。等待期间有 50.11 毫秒与其他事务的 COMMIT 调用重叠。该组没有一次计时写入有过半总耗时与这些提交重叠。前序事务的其他阶段也在占用写入名额。探针能说明该组在哪里等待，无法解释另一轮的 249.85 毫秒，也无法完全区分设备延迟和调度耗时。

<a id="native"></a>

## 原生验收与恢复

[Linux](evidence/f3/amd64-attached-20261227/linux/f3.json) 与 [Windows](evidence/f3/amd64-attached-20261227/windows/f3.json) 都使用 [`68dabfc`](https://github.com/molicherry/Fons/commit/68dabfc12f7382daa72334c3b805b9c1ee97c842)、Go 1.26.0、GOMAXPROCS=4、PostgreSQL 17.12 和 SQLite 3.54.1。Linux 另运行 Redis 8.0.2。[Linux F2](evidence/f3/amd64-attached-20261227/linux/f2.json) 和 [Windows F2](evidence/f3/amd64-attached-20261227/windows/f2.json) 分别使用 Node 24.19.0 和 24.24.0。各套件含子测试且部分行为重叠，分开列出数量。

| 系统 | F1 | F2a | F2 单元 | Web 写入 | 浏览器 | Web SDK | F3 维护 | F3 CLI |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Linux | 310 | 447 | 184 | 28 | 8 | 4 | 296 | 4 |
| Windows | 293 | 434 | 149 | 28 | 8 | 4 | 276 | 3 |

Linux 联合竞态检测通过 25 个包的 889 项测试，零失败、零跳过。[Linux F2a](evidence/f3/amd64-attached-20261227/linux/f2a.json) 和 [Windows F2a](evidence/f3/amd64-attached-20261227/windows/f2a.json) 各跑三轮八并发预算，处理器发布摘要一致。[许可清单](evidence/f3/amd64-attached-20261227/notices-index.json)与依赖盘点一致。[Windows 交叉构建](evidence/f3/amd64-attached-20261227/diagnostics/windows-cross.json)单独检查编译。

### 32 并发短测

每行统计三轮。[Linux 处理器](evidence/f3/amd64-attached-20261227/linux/processors.json)与 [Windows 处理器](evidence/f3/amd64-attached-20261227/windows/processors.json)统计每秒首次接受的请求、成功延迟和明确拒绝数。所有被拒绝的操作沿用原 ID 重试一次后成功。各平台的两行工作区统计每秒完成的 HTTP 调用，均无错误。峰值 RSS 包含适用的生命周期样本。

| 平台 | 配置 | 每秒速率范围 | 最差 p99 毫秒 | 首次拒绝 | 峰值 RSS，KiB |
| --- | --- | ---: | ---: | ---: | ---: |
| Linux | 内置 | 905.38 – 991.09 | 37.12 | 0 | 23,352 |
| Linux | 单处理器 | 381.11 – 401.92 | 40.62 | 327 | 93,292 |
| Linux | 三级流水线 | 208.06 – 224.28 | 71.19 | 360 | 133,360 |
| Linux | SQLite 控制库 | 608.37 – 666.86 | 77.62 | — | 41,884 |
| Linux | PostgreSQL 控制库 | 428.94 – 443.92 | 150.74 | — | 33,464 |
| Windows | 内置 | 506.02 – 532.63 | 65.06 | 0 | 26,260 |
| Windows | 单处理器 | 234.06 – 237.97 | 87.35 | 225 | 106,468 |
| Windows | 三级流水线 | 137.71 – 139.96 | 198.87 | 142 | 143,232 |
| Windows | SQLite 控制库 | 706.77 – 926.56 | 98.60 | — | 37,800 |
| Windows | PostgreSQL 控制库 | 699.88 – 735.51 | 57.70 | — | 33,028 |

两平台均对 Host 和数据源队列各测三次。每个队列拒绝了 96 个超量请求。各组等待者取消一半，释放的名额都可重新填满。最大等待 p99 为 861 微秒，回收最多 518 微秒。最终队列均为空。

### 活跃与空闲阶段

每个活跃阶段后都有等长的空闲阶段。末三行来自[处理器延长验收](evidence/f3/amd64-attached-20261227/linux/processors-extended.json)和[工作区延长验收](evidence/f3/amd64-attached-20261227/linux/f3-extended.json)。流水线每周期停用再激活并执行 64 次操作。工作区每周期写入八条。末列为重启后核对的流水线操作数或清理后保留的业务行数。

| 平台 | 配置 | 每阶段分钟数 | 周期数 | 空闲结束 RSS，KiB | 句柄峰值 | 匹配操作或保留行数 |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Linux | 三级流水线 | 3 | 12 | 113,800 | 16 | 2,785 |
| Linux | SQLite 控制库 | 3 | 90 | 40,524 | 30 | 12,737 |
| Linux | PostgreSQL 控制库 | 3 | 90 | 28,180 | 22 | 12,737 |
| Windows | 三级流水线 | 3 | 12 | 48,756 | 165 | 2,785 |
| Windows | SQLite 控制库 | 3 | 90 | 19,992 | 203 | 12,737 |
| Windows | PostgreSQL 控制库 | 3 | 90 | 18,728 | 174 | 12,737 |
| Linux | 三级流水线 | 30 | 120 | 89,696 | 16 | 9,697 |
| Linux | SQLite 控制库 | 30 | 900 | 34,312 | 30 | 19,217 |
| Linux | PostgreSQL 控制库 | 30 | 900 | 19,320 | 22 | 19,217 |

延长测试的流水线共用 121 个代次。清理后每个工作区剩一条事件、一个任务和一条回执。清理最长耗时 13,151 毫秒。样本中每个 PostgreSQL 库最多 9 个连接。工作区在 168 毫秒内完成停机，剩余工作线程、会话和流均为零。

### HTTP 中断与离线回退

Linux 上的[中断客户端](../tests/f2/http_restart_linux_test.go)分别在三轮 32 请求中按不同阈值终止进程，另留一个未发送完的请求。已收响应头只给出已提交数的下界。测试读取回执及业务效果后只重试缺失的操作。未发送完的请求没有提交。已确认的操作全部保留，恢复的记录均为修订 1。

| 配置 | 成功响应头中断阈值 | 实际收到成功响应头 | 重启时已提交 | 重试数 | 最终记录数 |
| --- | ---: | ---: | ---: | ---: | ---: |
| postgres | 1 / 8 / 16 | 1 / 8 / 16 | 1 / 8 / 16 | 71 | 10,097 |
| sqlite | 1 / 8 / 16 | 1 / 8 / 16 | 1 / 8 / 16 | 71 | 10,097 |
| web | 1 / 8 / 16 | 1 / 12 / 20 | 1 / 18 / 26 | 51 | 10,097 |

纯 Web 最后一轮在中断前收到了 20 个成功响应头，数据库已提交 26 笔。只重试缺失的六笔就完成了这一轮。这也说明了恢复时先查回执再补交的作用。

[离线恢复套件](f3-recovery.zh-CN.md)覆盖数据库和制品摘要、发布及迁移中断、所有权丢失、提交结果不明和回退。两平台的隔离升级均到达修订 2，回退后重开修订 1。旧程序、旧命令和已使用副本均被拒绝。Linux 验证 Redis 故障与降级、依次中断两个对等进程，并在 SIGTERM 后 6 毫秒内停机。Windows SCM 两次停止 LocalService 进程分别耗时 150 和 25 毫秒，已释放锁与监听。各停机场景均核实只有一次任务效果。

<a id="systems"></a>

### Windows Server 2022 amd64

[处理器](https://github.com/molicherry/Fons/actions/runs/52019748054)和[工作区](https://github.com/molicherry/Fons/actions/runs/52019748062)在相同修订上通过。[CI 记录](evidence/f3/amd64-attached-20261227/diagnostics/windows-runs.json)列出三个已校验的下载包摘要。Windows 运行了 4 项 Host 装配和 4 项内嵌笔记应用测试。完整的独立应用与延长验收来自 Linux。Windows [默认程序](evidence/f3/amd64-attached-20261227/windows/f2a.json)保持 7,785,472 字节和 168 个包，与 `386a352` 一致。

处理器预算使用独立固定 NTFS 数据卷。原生测量后再运行[双卷诊断](evidence/f3/amd64-attached-20261227/windows/volumes.json)。144 组 A12 有 144 组达标，24 组 F2a 有 24 组达标。首个指标为 4 KiB 写入并同步的耗时，每卷 1,024 个样本。其余单元格依次为每秒调用中位数 / 速率 CV / 最差 p99 毫秒。A12 每格速率取 12 个实测组，最差 p99 还包含预热。F2a 每格四次八并发运行。评估其他卷时还需参考[此前的超限记录](f3-application.zh-CN.md#systems)。

| NTFS 卷 | 同步 p99 / 最大值，毫秒 | A12 并发 8 | A12 并发 32 | F2a 单处理器 | F2a 流水线 |
| --- | ---: | ---: | ---: | ---: | ---: |
| 系统卷 | 9.57 / 50.80 | 142.58 / 2.72% / 154.96 | 138.49 / 2.67% / 304.80 | 138.33 / 1.03% / 131.12 | 129.21 / 0.70% / 145.53 |
| 数据卷 | 0.50 / 2.54 | 564.18 / 1.85% / 19.45 | 502.79 / 1.97% / 69.27 | 319.78 / 0.57% / 29.92 | 177.78 / 0.70% / 111.95 |

<a id="verify-app"></a>

## 复核证据

请保留完整 Git 历史，检出含[此索引](evidence/f3/amd64-attached-20261227/index.json)及匹配源码的[文档修订](https://github.com/molicherry/Fons/tree/08ea974e54933ad9c81f1d7654617f79dd835310)。准备 Python 3.12 和[锁定的校验库](../prototypes/f0/requirements.txt)。以下命令离线读取保存的报告，将重建的 A 用例引用与归档索引对照。无需启动数据库或浏览器。

```bash
set -euo pipefail
archive=docs/evidence/f3/amd64-attached-20261227
work=$(mktemp -d)
python3 -B scripts/review-f3.py --test-rejections "$archive"
python3 -B tests/f3/review_notebook.py --joined \
  --report "$archive/linux/application.json" --native "$archive/linux" > "$work/reuse.json"
python3 -B - "$archive/diagnostics/consumer-reuse.json" "$work/reuse.json" <<'PY'
import json, sys
from pathlib import Path
saved, checked = (json.loads(Path(p).read_bytes()) for p in sys.argv[1:])
if saved != checked:
    raise SystemExit("consumer reference mismatch")
print(len(checked["cases"]), "A cases")
PY
```

索引的 SHA-256 为 `2af206d4959df62cd8454a6ce8cc689b03ebce2356784bca72c50d1d2ba9103e`。复核检查索引及其列出的 53 个文件，重建 32 个 A 用例。两组各 63 份被改动的报告及一项范围不匹配的检查均被拒绝。修正后的观测复核程序还单独拒绝了 16 项内存改动，包含错误的事件名、缺失轮次、子集数量超限、关闭同步及效果缺失。

以下附加复核使用检出目录中的 F2 校验函数重新计算外部观测对照。归档的源码文本只用于计算摘要。

```bash
set -euo pipefail
archive=docs/evidence/f3/amd64-attached-20261227
python3 -B - "$archive" <<'PY'
from datetime import datetime as dt, timedelta
import hashlib, json, runpy, sys
from pathlib import Path
import statistics as st
sys.path.insert(0, "tests/f3")
from compare_data import ARMS, PLAN, summary

d = Path(sys.argv[1]) / "diagnostics"
read = lambda path: json.loads(path.read_bytes())
sha = lambda path: hashlib.sha256(path.read_bytes()).hexdigest()
smoke = runpy.run_path("scripts/review-f3.py")["smoke"]
if not __debug__:
    raise SystemExit("Use Python without -O")
log = read(d / "http-checkpoints.json")
assert set(log["profiles"]) == {"recovery", "application"}
for key, group in log["profiles"].items():
    parent = d / ("full-http-" + key + ".json")
    rows = read(parent)["runs"]
    assert group["parent_sha256"] == sha(parent)
    gaps = []
    for i, (r, cp) in enumerate(zip(rows, group["observations"], strict=True)):
        a, b = dt.fromisoformat(cp["started"]), dt.fromisoformat(cp["completed"])
        end = dt.fromisoformat(r["ended"])
        assert dt.fromisoformat(r["started"]) <= a <= b <= end
        assert abs((b - a).total_seconds() * 1000 - cp["total_ms"]) <= 2
        measured = r["result"]["measured"]
        for j, m in enumerate(measured):
            if r["iteration"] and m["p99_ms"] >= 250:
                bound = end - timedelta(seconds=sum(x["elapsed_s"] for x in measured[j+1:]))
                gaps.append(dict(process=i, measured_batch=j, latest_possible_end=bound.isoformat(),
                                 separation_ms=round((a - bound).total_seconds() * 1000, 3)))
    assert gaps == group["high_p99"]
    print(key, gaps)

path = d / "full-http-application.json"
reference = read(path)
for prefix, version, reader, launcher in (
    ("", "v1", "wait-observer.go.txt", "study-external.py.txt"),
    ("pg17-", "v2", "wait-pg17.go.txt", "study-pg17.py.txt"),
):
    observations, observers = [], set()
    for tag in ("calibration", "forward", "reverse"):
        data = read(d / ("http-observation-" + prefix + tag + ".json"))
        o = data["observer"]
        assert data["schema"] == "fons.f3-external-observation/" + version
        assert data["calibration_only"] == (tag == "calibration") and data["reversed"] == (tag == "reverse")
        assert data["artifacts"] == reference["artifacts"] and data["budget_sha256"] == reference["budget_sha256"]
        assert o["poll_ms"] == 10 and o["client_log_gap_us"] == 5000 and o["read_only"]
        if prefix:
            assert o["pg17"] == dict(server_version_num=170012, fsync="on", synchronous_commit="on",
                                    wal_sync_method="fdatasync", events=["IO.WalSync","IO.WalWrite",
                                    "Lock.transactionid","LWLock.WALWrite"])
        observers.add(o["binary_sha256"])
        fields = ["started_ns","ended_ns","databases","active","wal_sync","wal_write",
                  "other_io","lock","lwlock_or_bufferpin","other_wait"]
        if prefix:
            fields.extend(["lock_transactionid","lwlock_walwrite"])
        assert o["classification"] == fields
        assert o["watch_sha256"] == sha(d / reader)
        assert o["study_sha256"] == sha(d / launcher)
        assert o["wake_sha256"] == sha(Path("tests/f3/wake.py"))
        assert data["parent_sha256"] == sha(path) and data["verdict"] == "passed"
        assert data["client_sha256"] == reference["client_sha256"]
        assert data["binary_sha256"] == reference["binaries"]["candidate"]
        assert data["candidate"] == reference["candidate"] == log["candidate"]
        itinerary = [PLAN[0][::-1], *[x[::-1] for x in PLAN[:0:-1]]] if tag == "reverse" else PLAN
        if tag == "calibration":
            itinerary = itinerary[:1]
        expected = [(i, *ARMS[k]) for i, group in enumerate(itinerary) for k in group]
        runs = []
        for (i, label, profile), r in zip(expected, data["runs"], strict=True):
            arm = "plain" if label == "previous" else "watched"
            assert (r["iteration"], r["arm"], r["profile"], r["exit"]) == (i, arm, profile, 0)
            smoke({profile: r["result"]}, reference["budget_sha256"], {profile})
            assert (arm == "watched") == ("external" in r)
            if arm == "watched":
                assert any(row[3] for row in r["external"]["postgres"])
                for a, b, databases, active, *w in r["external"]["postgres"]:
                    assert 0 <= a < b <= r["clock_ns"] and databases in (0, 1)
                    assert len(w) == (8 if prefix else 6) and min(w) >= 0 and sum(w[:6]) <= active
                    if prefix:
                        assert w[6] <= w[3] and w[7] <= w[4]
            runs.append(dict(r, build=label))
            marks = r["stamps"]
            assert len(marks) == 18 and all(x[3] <= y[3] for x, y in zip(marks, marks[1:]))
            for first, last, m in zip(marks[::2], marks[1::2], r["result"]["measured"], strict=True):
                n, j = m["concurrency"], m["repetition"]
                assert first[:3] == [n, j, 32] and last[:3] == [n, j, 192]
                a, b = first[3], last[3]
                assert 0 <= a <= b <= r["clock_ns"] and abs(last[5] - m["p99_ms"]) <= .005001
                assert abs(last[4] - m["p95_ms"]) <= .005001 and abs(last[6] - m["elapsed_s"]) <= .005001
                if not i:
                    continue
                aligned = abs((b-a)/1e6 - m["elapsed_s"] * 1000) <= 5
                observations.append((profile, n, arm, m, aligned, r.get("external"), a, b))
        if tag != "calibration":
            assert data["comparisons"] == summary(runs)
    assert len(observers) == 1 and len(observations) == 1728
    for key in sorted(set(row[:3] for row in observations)):
        rows = [row for row in observations if row[:3] == key]
        assert len(rows) == 144
        values = [x[3]["p99_ms"] for x in rows]
        rates = [x[3]["ops_per_second"] for x in rows]
        print(version, key, "rate CV% median worst slow unaligned", st.harmonic_mean(rates),
              100 * st.pstdev(rates) / st.mean(rates), st.median(values), max(values),
              sum(x >= 100 for x in values), sum(not row[4] for row in rows))

# Only v2 checked the event names against pg_wait_events.
for slow in (True, False):
    counts = dict(rows=0, sync=0, wal=0, io=0, lock=0, light=0, xid=0, write_lock=0, sql=0, gaps=0, busy=0, throttles=0)
    ratios = {}
    for profile, n, arm, m, aligned, sample, a, b in observations:
        if arm != "watched" or not aligned or (m["p99_ms"] >= 100) != slow:
            continue
        counts["rows"] += 1
        pg = [r for r in sample["postgres"] if a <= r[0] < r[1] <= b]
        for i, k in enumerate(("sync", "wal", "io", "lock", "light"), 4):
            counts[k] += any(r[i] for r in pg)
        if n == 32:
            totals = ratios.setdefault(profile, [0] * 5)
            totals[0] += 1
            totals[1] += len(pg)
            for i, col in enumerate((4, 10, 11), 2):
                totals[i] += sum(r[col] > 0 for r in pg)
        counts["xid"] += any(r[10] for r in pg)
        counts["write_lock"] += any(r[11] for r in pg)
        counts["sql"] += any(r[1] - r[0] >= 10_000_000 for r in pg)
        for k in ("gaps", "busy", "throttles"):
            counts[k] += any(x < b and y > a for x, y, *_ in sample[k])
    print("slow" if slow else "others", counts)
    for profile, (batches, samples, *waits) in sorted(ratios.items()):
        print("c32", profile, batches, samples, *(round(v * 100 / samples, 2) for v in waits))
PY
```

重跑时在**实测源码修订**执行[原生验收](f3-acceptance.zh-CN.md)及[独立应用命令](f3-acceptance.zh-CN.md#application-run)。复核[上一轮应用归档](f3-application.zh-CN.md#verify-app)时切换到[对应文档修订](https://github.com/molicherry/Fons/tree/fc034011e0accc5c8257a88ec9813507acc3e22a)，各轮源码清单和复核器有差异。报告摘要以本地 Git 历史为依据。实机断电、任意存储设备及 SDK 的通用兼容性不在结论内。ARM64 继续暂缓。
