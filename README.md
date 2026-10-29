# Fons（源）

Fons 是以数据库保存权威状态、以 Go 运行后端模块的通用应用与插件框架。默认提供 TypeScript + React 前端，也支持纯后端应用。

**当前状态：设计阶段。** 仓库尚无可运行框架、SDK 或发行制品；下列能力均为设计目标，支持范围以实现后的验收证据为准。

- 默认使用 SQLite，也计划支持 PostgreSQL 主库及按需附加数据源。
- 提供可信内置 Go 模块、受限 Wasm 处理插件和可信 React 展示插件。
- 分别管理持久配置与实际运行状态，明确事务、授权、生命周期和故障恢复边界。
- 首版目标为单 Application、单 Host，面向 Linux/Windows 的 amd64 与 arm64。

## 项目文档

- [项目设计方案](docs/design.zh-CN.md)：架构、契约、实施阶段和验收基线。
- [实施计划](docs/implementation-plan.zh-CN.md)：从空仓库开始的开发批次、依赖关系及完成条件。
- [工程开发与决策记录规范](docs/development.md)：人类维护者与不同 coding harness 共用的开发规则、笔记状态及验证边界。
- [贡献指南](CONTRIBUTING.md)：开发入口、提交要求和统一检查命令。

实现期间先完成风险原型与最小端到端业务闭环，再逐步交付独立 UI、多数据源和发布能力。Talus 在前期提供代表性场景用于验证接口，正式迁移安排在框架发布之后。

Fons、`fons` 和 `@fons/web` 均为工作命名。发行许可、精确依赖版本及正式支持矩阵将在对应实施阶段确定。

开发规则入口包括 `AGENTS.md`、`CLAUDE.md`、`GEMINI.md`、Copilot 指令和 Cursor 规则；它们引用同一份公共规范。可选的仓库内 skill 也只作为入口，实际加载取决于对应客户端。使用 Node.js 22+ 可运行 `npm run verify-notes` 和 `npm run test:notes`，无需安装 npm 依赖；这些工具不属于后端运行依赖。
