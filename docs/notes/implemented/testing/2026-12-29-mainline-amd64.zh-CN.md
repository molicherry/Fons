# Agent Note: 在 amd64 上复核合并结果

Status: implemented

[English](2026-12-29-mainline-amd64.md) | 简体中文

## Problem

含[应用工具包](../../../f4-apps.zh-CN.md)的分支与默认分支的 F0 基线已相差多个阶段。部分原生工作流只在旧验收分支执行。历史[发行复核](../../../f4-production.zh-CN.md)要求工作流、程序源码和提交祖先完全匹配。

## Decision

用合并提交保留所有祖先。对 PR 的合并结果和 `main` 推送执行只读检查。复用 Windows F2a 和 F2/F3 验收、Linux 构建对照和离线评审。使用新入口运行已实测的 F4 程序和两种应用工具包。核对事件、仓库、检出提交及基线，逐项比对原报告中的制品摘要。保持旧版发行工作流和观察数据原样。新增任务只导出有大小限制的报告。较长的 Linux 数据库及恢复测试在实际合入的提交上单独进行。

分别触发 [Windows 处理器](../../../../.github/workflows/f2a-processors.yml)和[工作区](../../../../.github/workflows/f2-workspace.yml)验收。[首次 PR 运行](https://github.com/molicherry/Fons/actions/runs/52484095477)在同一工作流调用两者，两个任务共用一个运行编号。[F3 复核器](../../../../scripts/review-f3.py)要求两个独立运行编号。保留这项检查。面向 `main` 的 PR 和推送到 `main` 的提交均触发两组测试，即使变更路径超过 GitHub 的比较上限也要运行。

保留全部 F0 Linux 用例。仅限 amd64 的运行使用独立登记表摘要，验证操作系统与处理器。仅在此模式下省略 Windows ARM64 交叉编译。保留原完整登记表和原生验收受阻结论。默认程序保持不变。

## Alternatives considered

修改三份已实测工作流会使输入复核失败。压缩合并会丢弃 SDK 和迁移验证依赖的历史。给贡献代码写入权限会赋予测试多余的仓库访问权。

## Verification

[工作流](../../../../.github/workflows/mainline-amd64.yml)通过 actionlint 1.7.9 检查。七项事件与制品测试通过，覆盖合并双亲顺序颠倒、运行身份错误、工具包字节被替换、新建数据库副本、重复摘要和回放次数被修改。22 项 F0 证据测试、4 项契约检查和 22 项笔记测试均通过。[仅限 amd64 模式](../../../f0-prototypes.zh-CN.md)保持原生验收受阻结论。PR 和推送的运行编号分别与各自实际提交编号一同保留。工作流定义本身不能证明原生验收通过。

[首次 Windows 任务](https://github.com/molicherry/Fons/actions/runs/52484095477/job/162365653730)在新增的报告对比处失败。新建的 SQLite 数据库含新的执行身份，回退副本摘要随之变化。复用原 [E08 升级复核器](../../../../scripts/review-f4.py)，要求各份 SHA-256 互不相同，升级与回退结果精确匹配。稳定字段、交付包字节、程序摘要、SDK 报告和运行身份仍须逐项核对。

## Consequences

托管机器和性能会变化。保留失败，修正后复测相同断言。自动验收不授予发行权限。ARM64 继续暂缓。
