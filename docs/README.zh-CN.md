# Fons（源）

[English](../README.md) | 简体中文

Fons 是以数据库保存权威状态、以 Go 运行后端模块的通用应用与插件框架。默认提供 TypeScript + React 前端，也支持纯后端应用。

**当前状态：F1 本地无界面实现。** 仓库已有可运行的 SQLite 应用和本地 CLI，并保留 Linux amd64 回归证据。公共 SDK、完整插件及多源框架仍是设计目标，不宣称已发行或支持四平台。当前产品迭代暂缓 ARM64。

- 默认使用 SQLite，也计划支持 PostgreSQL 主库及按需附加数据源。
- 提供可信内置 Go 模块、受限 Wasm 处理插件和可信 React 展示插件。
- 分别管理持久配置与实际运行状态，明确事务、授权、生命周期和故障恢复边界。
- 首版目标为单 Application、单 Host，面向 Linux/Windows 的 amd64 与 arm64。

## 项目文档

- [项目设计方案](design.zh-CN.md)：范围、总体架构、实施阶段和验收基线。
- [架构约束与公共契约](architecture-constraints.zh-CN.md)：目录依赖、所有权、身份、错误、重试和跨模块不变量。
- [详细设计交付索引](detailed-design/README.zh-CN.md)：内核、处理插件、Web、数据源与持久执行的详细设计，交接标准和未决项。
- [验收规格](acceptance-spec.zh-CN.md)：A01～A12 的夹具、故障触发、预期结果与证据要求。
- [实施计划](implementation-plan.zh-CN.md)：从空仓库开始的开发批次、依赖关系及完成条件。
- [F1 无界面应用](f1-headless.zh-CN.md)：当前 SQLite 应用的构建、初始化、调用、恢复和验证。
- [F0 原型执行](f0-prototypes.zh-CN.md)：一次性实验、用例覆盖、复现命令与原生平台阻塞。
- [工程开发与决策记录规范](development.zh-CN.md)：人类维护者与不同 coding harness 共用的开发规则、笔记状态及验证边界。
- [贡献指南](CONTRIBUTING.zh-CN.md)：开发入口、提交要求和统一检查命令。

设计基线统一公共契约与子系统设计。`prototypes/f0` 保留一次性实验，独立根 Go 模块实现固定 F1 业务闭环；实际覆盖和剩余边界见 [F1 验收映射](f1-acceptance.zh-CN.md)。独立 UI、多数据源、SDK 发布和发行资格验证留待后续。详细设计草案不等于契约已经冻结或功能已经验收。Talus 在前期提供代表性场景，正式迁移安排在框架发布之后。

Fons、`fons` 和 `@fons/web` 均为工作命名。发行许可、精确依赖版本及正式支持矩阵将在对应实施阶段确定。

开发要求统一写在工程规范中，`docs/CONTRIBUTING.md` 和根目录 `AGENTS.md` 提供通用入口。项目不维护具体开发工具的专属配置或 skill 包装。使用 Node.js 22+ 可运行 `npm run verify-notes` 和 `npm run test:notes`，无需安装 npm 依赖；这些工具不属于后端运行依赖。
