# F0 原型执行与证据

[English](f0-prototypes.md) | 简体中文

`prototypes/f0` 中的一次性实验对应 [F0-E01～E04](acceptance-spec.zh-CN.md#15-f0-风险实验交付规格)。它们是测试夹具，不是生产框架或已发布 SDK。本次不修改验收规范。

| 实验 | 可执行证据 | 仍然存在的边界 |
| --- | --- | --- |
| F0-E01 | 两个辅助进程、独立 PG 实例锁／业务连接、数据库观测的等待、旧 epoch 事实／回执、超时／断连／序列化 | 仅锁定的 PG 组合，不代表所有数据源 |
| F0-E02 | 真实 Go guest、严格 imports、数据／内存／授权／预算、四种取消与回收、原生／单段／三段成本 | 原型预算；SDK 和平台资格验证另行完成 |
| F0-E03 | 独立构建、完整模块／chunk 图、发送前验证字节、真实 L1/L2 命令／刷新／迟到响应 | 受控 Node 夹具，不是生产 Go Host |
| F0-E04 | SQLite 备份、Wasm／import／取消、本地通道及发布探针 | 仍需 Windows arm64 原生证据 |

## 前置条件

使用 [candidates.json](../prototypes/f0/candidates.json)：Go 1.26.0、Node 24.19.0、pnpm 11.25.0、PostgreSQL 16.14、Python 3.12、jsonschema 4.26.0。Go／pnpm 锁固定依赖解析。选定候选最低 OS 不代表已经验证。O02 的发行许可决定及完整传递依赖许可清单仍未关闭。

```sh
python3 -m venv /tmp/fons-f0-python
. /tmp/fons-f0-python/bin/activate
python3 -m pip install -r prototypes/f0/requirements.txt
cd prototypes/f0/p3-react
pnpm install --frozen-lockfile
pnpm exec playwright-core install chromium
cd ../../..
docker run -d --rm --name fons-f0-pg \
  -e POSTGRES_PASSWORD=f0proto -e POSTGRES_DB=fons \
  -p 127.0.0.1:55432:5432 \
  postgres:16.14@sha256:95206741a5b214807675e14165369d05b93a9cf692223b616d07cca227e74b0b
export F0_PG_DSN='postgres://postgres:f0proto@127.0.0.1:55432/fons?sslmode=disable'
```

Playwright 需要文档规定的系统库，可在受支持的 Linux runner 上用 `install --with-deps chromium` 安装。`CHROME_BIN` 或 `PLAYWRIGHT_CHROMIUM_EXECUTABLE` 可指定已有浏览器，报告记录实际版本。Node 是原型开发依赖。

P1 创建并清理随机私有 schema 和锁键。P2 在取消 import 前用 `pg_stat_activity` 观察真实 PostgreSQL 等待；仅定时器的单元夹具不能使该数据库用例通过。

## 执行与校验

在仓库根目录选择新输出目录：

```sh
python3 prototypes/f0/run-evidence.py --out /tmp/fons-f0-run-1 --require-linux
# 等价 npm 入口：
npm run verify:f0 -- --out /tmp/fons-f0-run-2 --require-linux
python3 prototypes/f0/coverage.py --dir /tmp/fons-f0-run-1 --require-linux
```

需要自动分配输出时，`npm run verify:f0 -- --require-linux` 会创建、打印并保留新的系统临时目录。裸 `npm run verify:f0` 选择全局检查，因此即使 Linux 实验全部通过，原生 Windows 验收 blocked 时仍退出 2。新的临时运行不改写保留运行的索引。

`--go /path/to/go` 或 `FONS_GO` 指定 Go 1.26.0 编译器；runner 设置 `GOTOOLCHAIN=local`，不会将 Go 1.25 自动升级。`--dsn` 指定另一个一次性 PG，`--timeout` 限制每个命令。显式输出目录非空时拒绝运行，避免重跑复用旧成功。

覆盖检查省略 `--dir` 时，按 `evidence/index.json` 的 `current_linux_run` 选择目录，不使用历史顶层报告。索引缺失、格式错误或指向外部目录均报错；显式 `--dir` 不使用索引。

runner 构建真实 guest，执行 Go／证据回归、PG／Wasm／Linux 探针、正反例信封校验、锁定 UI 构建、Node 测试、真实 Chromium 集成及 Windows arm64 交叉编译。交叉编译仅算构建证据。

保留完整运行目录：

- `run.json`：命令、退出码、时间、环境／工具版本、基线／HEAD SHA、执行源码／规范／依赖锁身份及制品摘要。
- `coverage.json`：显式必需用例覆盖，分别记录 Linux／原生／全局结果。
- `p1-ownership.json`、`p2-processor.json`、`p2-schema.json`、`p3-react.json`、`p4-windows-arm64-linux.json`：原始实验结果。
- `logs/`、`p2-envelopes/`、`bin/`：原始日志、协议夹具和编译探针。

`acceptance-cases.json` 登记必需用例，不把缺失／失败／阻塞提升为通过。所有模式均以 0 表示所选检查 passed、1 表示 failed、2 表示 blocked／not-run。默认选择全局 verdict；`--require-linux` 显式选择 Linux；`--require-native` 要求 Linux 加上带有原生检查的 Windows arm64 原始报告。Linux 可通过而全局结果仍 blocked。

源码身份包含工作树新增代码、机器表示、依赖锁和规范性契约，排除生成产物及非规范性结果／使用说明。记录结果不改变被测代码。代码／规范／依赖锁或保留制品字节变化都会使校验失效。摘要用于发现意外替换，不是签名。

`prototypes/f0/evidence` 顶层旧 JSON 是历史记录，不是当前验收。证据索引指向保留的新运行。完整 CI 制品包含 Git 忽略的二进制；重新校验摘要需要保留该完整包。

## Windows arm64 原生执行

使用原生 arm64 PowerShell 和原生 arm64 Go：

```powershell
pwsh -File prototypes/f0/p4-windows-arm64/verify.ps1 -Out C:\f0-evidence\p4-windows-arm64.json -CandidateMinimumOS "Windows 11 arm64 (build 22000)" -CandidateMinimumBuild 22000
```

脚本自行构建 guest，在所有退出路径恢复 GOOS／GOARCH，记录 OS／进程／编译器检查和依赖锁身份，运行 named-pipe／发布探针。非原生执行退出 2。局部 API 成功不会关闭明确 blocked 的发布持久性结果。可用 `--native-report /path/to/p4-windows-arm64.json --require-native` 将原始原生报告与新 Linux 运行合并，仍需可信原生 runner。

## 回归与 CI

ARM64 暂缓期间，CI 向 `run-evidence.py` 和 `coverage.py` 同时传入 `--amd64-only --require-linux`。此范围使用独立的登记表摘要，保留全部 Linux 用例，要求本机探针报告 `linux/amd64`，省略 Windows ARM64 交叉编译，F0-E04 保持受阻。上文未使用此选项的命令仍按原范围执行。

```sh
npm run test:f0-evidence
cd prototypes/f0
go test -count=1 ./...
cd p3-react
pnpm test
```

`FONS_F0_PG_DSN` 启用 Go 的真实 PG 集成，runner 同时设置它和 `F0_PG_DSN`。缺少浏览器／数据库不能算验收成功。在 GitHub Actions 中，运行器为 PostgreSQL 容器分配动态端口，只有 F0 验收步骤使用该端口。本地示例仍使用 `55432`。[F0 工作流](../.github/workflows/f0-prototypes.yml) 执行可用 Linux 检查，失败时也保留原始证据；不提供 Windows arm64 环境、不决定许可、不配置合并规则、不证明 F3/F4 支持。结束后使用 `docker rm -f fons-f0-pg` 删除一次性数据库。
