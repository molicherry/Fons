---
name: fons-engineering-notes
description: 在 Fons 中进行非平凡的行为、架构、契约、权限、事务、工具链或测试策略改动，或维护决策笔记时使用。遵守项目公共规范；不为纯机械修改创建笔记，不增加重复确认步骤。
---

# Fons 工程决策记录

这是 Fons 自有的仓库内 skill 入口，不是上游 write-notes-like-deepseek 的原样安装包。

1. 阅读仓库根目录 [AGENTS.md](../../../AGENTS.md) 与 [工程规范](../../../docs/development.md)。路径相对于本文件；执行命令时使用仓库根目录。
2. 检索相关活跃笔记，按规范判断是否需要新建、更新或取代决定；真实备选及验证依据不得虚构。
3. 按现有任务授权完成实现与验证，再同步笔记状态。已采纳但未实现的设计不能标为 implemented。
4. 使用 [模板](../../../docs/templates/notes/proposed.md)；完成后运行 `npm run verify-notes`。归档历史使用公共规范规定的基线检查。

详细规则只在公共规范维护。支持 Agent Skills 的客户端可以发现本入口；其他客户端通过各自项目规则或显式读取 AGENTS.md 使用同一规范。
