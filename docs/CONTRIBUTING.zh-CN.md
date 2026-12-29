# 参与 Fons 开发

[English](CONTRIBUTING.md) | 简体中文

开始前阅读 [公共开发入口](AGENTS.zh-CN.md)、[工程开发与决策记录规范](development.zh-CN.md) 和本次任务相关设计。规则同样适用于人工开发与不同 coding harness。

Fons 已有 [amd64 私有候选版](f4-apps.zh-CN.md)。先按[详细设计交付索引](detailed-design/README.zh-CN.md)核对任务范围的契约和未决项，开发批次见 [实施计划](implementation-plan.zh-CN.md)。设计负责人交付架构、详细契约及验收条件；实施团队提供原型和运行证据。先用可复现样例证明关键假设，再扩展能力。

提交时：

- 非平凡决策与相关实现、验证在同一交付变更中维护；机械修改无需凑一篇笔记。
- 报告实际执行的检查、结果及限制。更改设计契约时同步对应 AR 约束、子系统设计、Schema/示例和 A 编号验收项；同时说明兼容、迁移与未决项影响。内部实现调整不需要复制整套设计。
- 使用 Node.js 22 或以上运行 `npm run verify-notes`；修改校验器时运行 `npm run test:notes`。无需安装 npm 依赖，Node 仅用于开发检查。
- 归档变更使用 `npm run verify-notes -- --base <变更前提交>` 核对历史；无法解析基线必须修复，不能视为首次归档。
- PR 描述指出决策笔记，或简述无需笔记的原因。CI 不会自动判断取舍是否真实、业务行为是否正确。

- 修改文档时同步中英文版本，保持要求、契约编号、示例、状态和剩余限制一致。

## 合入检查

向 `main` 发起 PR。[主分支 amd64 验收](../.github/workflows/mainline-amd64.yml)对每个 PR 的临时合并提交执行检查，推送后再核对实际提交。合入验收分支时使用合并提交并保留完整历史。原生检查依赖精确历史祖先和三份原始 F4 工作流文件。新运行与既有证据分开记录。

[Windows 处理器](../.github/workflows/f2a-processors.yml)与[工作区](../.github/workflows/f2-workspace.yml)在两类事件中各自运行，保留两个独立运行编号用于 F3 复核。主分支工作流调用 Linux 构建对照及离线证据复核。两个原生任务检查 Go 调用方并重建应用工具包，Windows 还会演练原有私有交付。每次 PR 和向 `main` 推送时，笔记、F1 与 F0 Linux 检查各自独立运行。[Linux 长时测试](f3-acceptance.zh-CN.md)使用独立机器和实际合入提交。CI 通过不授予发布权限，也不会配置分支保护。

发布、推送、历史重写、生产变更和数据删除仍按任务授权与仓库管理规则执行。笔记制度本身不授予这些操作权限。
