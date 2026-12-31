# Fons（源）

[English](../README.md) | 简体中文

Fons 是使用 Go 开发的应用与插件框架，数据库保存权威状态。应用可以无界面运行，也可以启用 React 前端。

**默认使用 `go build ./cmd/fons` 构建本地 SQLite 与 CLI 程序。** 可选功能需要显式构建标签。[processor/v1](processor-v1.zh-CN.md) 与 [Web SDK v1](web-v1.zh-CN.md) 已在 Linux amd64 和 Windows Server 2022 amd64 上建立限定范围的兼容基线。[Go 装配预览](go-preview.zh-CN.md)支持独立应用注册可信模块并按需启用 React。[Go 源码基线](f4-freeze.zh-CN.md)已在实测预览范围内冻结。暂不批准公开 Go v1，ARM64 继续暂缓。

- `fons_wasm` 增加有序 Go/WASI 处理器、限定范围的授权和本地协同备份回退。
- 独立的 `cmd/fons-workspace` 通过 `fons_web` 提供独立 React 插件，通过 `fons_data` 提供 PostgreSQL、命名数据源、事件、持久任务和可选 Redis。两个标签可单选或合用。
- `cmd/fons-recovery` 负责工作区离线协同恢复，`cmd/fons-service` 支持在 Windows SCM 下运行可选工作区，两者均独立于默认构建。
- 分别管理持久配置与实际运行状态，明确事务、授权、生命周期和故障恢复边界。
- 首版目标为单 Application、单 Host，面向 Linux/Windows 的 amd64 与 arm64。

## 项目文档

- [项目设计方案](design.zh-CN.md)：范围、总体架构、实施阶段和验收基线。
- [架构约束与公共契约](architecture-constraints.zh-CN.md)：目录依赖、所有权、身份、错误、重试和跨模块不变量。
- [详细设计交付索引](detailed-design/README.zh-CN.md)：内核、处理插件、Web、数据源与持久执行的详细设计，交接标准和未决项。
- [验收规格](acceptance-spec.zh-CN.md)：A01～A12 的夹具、故障触发、预期结果与证据要求。
- [实施计划](implementation-plan.zh-CN.md)：从空仓库开始的开发批次、依赖关系及完成条件。
- [F1 无界面应用](f1-headless.zh-CN.md)：当前 SQLite 应用的构建、初始化、调用、恢复和验证。
- [F2a 可选处理器](f2a-processors.zh-CN.md)介绍版本固定、排序与授权。[备份和回退手册](f2a-recovery.zh-CN.md)介绍数据库与插件制品的协同恢复和升级。另见[原生验收结果](f2a-acceptance.zh-CN.md)。
- 按 [F2 工作区指南](f2-workspace.zh-CN.md)运行 Web 和数据服务，安装两个插件并演练恢复。[F2 验收报告](f2-acceptance.zh-CN.md)收录 Linux 与 Windows 证据。
- [工作区恢复](f3-recovery.zh-CN.md)涵盖协同备份、离线升级和回退。[F3 验收](f3-acceptance.zh-CN.md)说明原生验证方法和预算。[amd64 实测](f3-preview.zh-CN.md)列出[独立 Go 应用](go-preview.zh-CN.md)、E01～E08、读写性能、Linux 恢复和 Windows 覆盖范围。另见[早期测量](f3-stability.zh-CN.md#integrated)和[依赖清单](third-party.zh-CN.md)。
- [F4 amd64 私有交付](f4-release.zh-CN.md)涵盖 Linux 和 Windows 包、[原生重建与回退](f4-preview.zh-CN.md)以及 [SDK 兼容性检查](f4-compatibility.zh-CN.md)。
- [F4 最低系统矩阵](f4-support.zh-CN.md)分别记录原生调用方、打包程序和可选服务。离线复核及未决审批见[生产发行规范](f4-production.zh-CN.md)。
- 用 [F4.1 开发工具和标准模板](f4-tools.zh-CN.md)新建项目，按 [F4.2 安装和回退指南](f4-install.zh-CN.md)维护应用。另见[验收台账试点](releasebook.zh-CN.md)与[私有候选版验收和复现步骤](f4-apps.zh-CN.md)。
- [F4.3 存储与生产检查](f4-3.zh-CN.md)涵盖有序写入、逐卷测量、SDK 升级和七项未决发行条件。
- [F0 原型执行](f0-prototypes.zh-CN.md)：一次性实验、用例覆盖、复现命令与原生平台阻塞。
- [工程开发与决策记录规范](development.zh-CN.md)：人类维护者与不同 coding harness 共用的开发规则、笔记状态及验证边界。
- [贡献指南](CONTRIBUTING.zh-CN.md)：开发入口、提交要求和统一检查命令。

[F1 记录](f1-acceptance.zh-CN.md)覆盖默认组合。处理器 Host 和可选工作区各有独立的数据布局及恢复工具。Redis 8.0.2 进程验收覆盖 Linux。ARM64、物理断电与正式发行验收仍待完成。一次性 F0 实验位于 `prototypes/f0`。正式 Talus 迁移在发行后进行。

Fons、`fons` 和 `@fons/web` 是暂定名称。分发许可和正式支持矩阵尚未确定。

开发要求统一写在工程规范中，`docs/CONTRIBUTING.md` 和根目录 [AGENTS.md](../AGENTS.md) 提供通用入口。项目不维护具体开发工具的专属配置或 skill 包装。使用 Node.js 22+ 可运行 `npm run verify-notes` 和 `npm run test:notes`，无需安装 npm 依赖；这些工具不属于后端运行依赖。
