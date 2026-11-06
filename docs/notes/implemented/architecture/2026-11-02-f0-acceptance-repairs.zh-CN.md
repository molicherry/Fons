# Agent Note: 使 F0 实验与验收用例一致

Status: implemented

[English](2026-11-02-f0-acceptance-repairs.md) | 简体中文

## Problem

对 `02f6259` 的评审发现，单个原型步骤通过尚不能证明 F0-E01～E04 完成。PostgreSQL 错误屏障可能挂起，WASI 缺少必需的取消与成本变体，浏览器完整性检查发生在共享代码执行之后，Windows arm64 仍没有原生证据。历史证据必须与新运行区分。

## Decision

在不修改验收规范的前提下修复 `prototypes/f0` 中的一次性实验：PostgreSQL 对照 A01-03，WASI 对照 A06-01/04 和选定的 import 契约，Web 对照 A08-01/02，平台探针对照 F0-E04 的最小原生检查。增加有效的故障控制和回归测试。两个小型辅助进程和受控 HTTP 夹具即可，不建立生产 Host、SDK 或授权服务。

分别记录每个必需用例及变体的命令、版本、源码与依赖锁身份、限额和结果。只有所有必需项均有有效证据，整项 F0 实验才通过。缺少前置条件保持 blocked，未运行项保持 not-run，不把历史测量改称本次执行。Windows 原生验收在真正运行于 Windows arm64 前保持 blocked。

入口修正已使所选汇总一律以 0／1／2 表示 passed／failed／blocked 或 not-run。省略输出时创建并保留新的临时运行目录；省略覆盖输入时读取限定在证据目录内的当前运行索引，索引错误时不回退到历史顶层报告。显式输出仍拒绝非空目录。简短 README 写明 Go 1.26.0、本地工具链行为及显式编译器选择方式。

## Alternatives considered

保留现有脚本并缩小结论可以保存有价值的测量，但无法修复已知假阳性和缺少的测试入口。先完成生产框架会扩大范围，并推迟 F0 原本应支持的风险决策。因此采用有界、可独立运行的夹具。

## Delivered scope

- PostgreSQL 实验在任意 worker 出错时均能终止，观察实际锁等待和持久事实，并使用独立辅助进程。
- WASI 实验覆盖真实 guest 数据往返、import 预算／授权／内存、独立取消变体与回收，以及按预设预算测量的原生／单段／三段成本。
- Web 在发送字节前验证完整制品，执行真实 L1/L2 请求、刷新、旧响应和浏览器网络／模块证据实验。
- 平台探针提供最小本地通道和发布检查，不把 Linux 或交叉编译结果称为 Windows 原生通过。
- 运行可用检查并如实记录环境阻塞，中英文文档同步。

## Consequences

当前可用的 Linux 组合已有真实执行证据。缺少 Windows arm64 原生环境，继续保持 blocked；Windows API／交叉编译不能证明原生发布持久性。候选最低 OS、其他原生目标、发行许可及完整传递依赖许可清单仍未关闭。本次不修改既有归档记录。

唯一新增模块依赖是仅供 Windows 使用的 `github.com/Microsoft/go-winio v0.6.2`，已核对锁定版本 LICENSE 为 MIT，避免自行发明 overlapped pipe 取消与内存所有权处理。本次不决定核心／SDK 的发行许可。

## Verification

入口修正的 20 项证据／CLI 回归和 4 项 Schema 测试通过。裸 `npm run verify:f0` 在新的 `/tmp/fons-f0-*` 目录完成全部 18 条命令，再因 Windows 原生验收仍 blocked 而正确退出 2。通过索引保留该运行后，裸覆盖检查、`--require-linux`、`--require-native` 分别返回 2、0、2。先前保留运行仍可在 Git `c5a9d43` 查看，没有将旧 verdict 改称新结果。

- 安装前按 go.dev 元数据核验官方 Go 1.26.0 linux/amd64 归档大小和 SHA256；模块摘要校验通过。
- 统一 Linux 执行完整通过：双进程 PostgreSQL 16.14、真实 Go/WASI 与真实 PostgreSQL 等待 import、独立 Schema 检查、Chromium 156.0.8078.4，以及 Linux SQLite／通道／发布探针。
- 报告含 9 项 PG、36 项 Wasm、16 项浏览器和 5 项 Linux 平台用例；注册表另行声明必需验收覆盖，与附加回归用例区分。
- Go 测试及 `go test -race -count=1 ./...` 通过，包含真实 PG 集成和由 Go 工具链构建的 guest。证据回归覆盖漏用例、阻塞、源码／报告变化和错误提升原生通过；Schema 回归拒绝空／缺失证据及错误变为合法的反例。
- `npm run test:notes` 的 22 项测试通过。`npm run verify-notes -- --base 02f6259e7c710bbb5211d2f3b9e08e292bc25e76` 检查笔记及归档历史。`git diff --check` 通过。
- Windows arm64 探针交叉编译通过；原生执行、named-pipe 行为和发布持久性仍未验证，原生／全局汇总保持 blocked。

`prototypes/f0/evidence/index.json` 指向保留的新运行；完整 `run.json` 记录实际命令、源码／规范／依赖锁摘要、环境、制品和退出码。旧顶层报告保留为历史。新增只读 Linux CI 工作流保留相同证据包，不声称已经远端执行或配置为必需合并检查。

见双语[执行指南](../../../f0-prototypes.zh-CN.md)。最初的原型目录决策仍有效，并已[原位更新](2026-10-31-f0-risk-prototypes.zh-CN.md)。
