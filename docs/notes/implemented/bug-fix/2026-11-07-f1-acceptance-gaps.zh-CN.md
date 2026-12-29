# Agent Note: 修复 F1 准入、持久化与仓储边界

Status: implemented

[English](2026-11-07-f1-acceptance-gaps.md) | 简体中文

## Problem

首个无界面应用的评审发现：迁移错误可重新开放准入、离线重试可能伪报成功、取消会遗留无法推进的已登记操作，配置与数据库路径碰撞可生成不可用应用。命令接口还暴露不受限 SQL 事务，未保留完整读取依赖；Windows amd64 仅有交叉构建证据。影响 AR02～AR05、AR08、AR10～AR12、CORE-03/07/08/09、A01-02、A02-04/05、A03-01/04、A04-04、A05-03 及单库 A11。

## Decision

现已在完成准入决策前保留存储内部错误。维护入口返回持久操作的实际状态，不构造成功。已取消且尚未应用的管理请求，使用独立有界清理 context 结束登记。初始化与恢复均在创建存储前拒绝配置、数据库及 sidecar 的路径别名碰撞。

业务命令收到的 SQL 接口已替换为组合层绑定的 owner 仓储。由 Host 持有的读取会话保留实际约束性读取，在调用 owner 写入前于同一短写事务中核验。依赖校验覆盖行 revision、不存在条件及集合谓词；命令计划不能删除已捕获证据。原始 SQL 留在受信仓储实现及框架适配器，不宣称恶意原生代码隔离，也不发布 SDK。

已补反向回归及 Windows amd64 原生 CI 与平台行为用例。实际执行前 Windows 原生保持 not-run，两个 ARM64 目标按维护者要求暂缓。双语验收映射和保留证据随代码同步。

## Alternatives considered

保留 SQL 并要求各命令自行记住依赖，改动较小，但不能满足明确的 owner／依赖验收契约。解析任意 SQL 来限制表所有权容易遗漏，选择绑定领域仓储并在查询边界捕获读取。把所有取消操作留为 pending 可减少额外写入，却会令已接收请求无法推进；desired 未提交时用有界诊断结束操作更准确。交叉构建继续有价值，但不能证明 Windows 原生行为。

## Verification

迁移结果不明时关闭准入；离线失败／pending 重放保留实际状态。登记后取消不遗留永久 staged。路径碰撞在创建数据库前失败。约束性 B 变化时拒绝旧 A 计划，计算期间无关写可继续；命令只得到获准仓储能力。Windows 原生检查覆盖管道帧、排他、身份、发布与停止，执行缺口单独报告。已执行平台的 race、vet、构建、文档检查和源码／日志摘要通过。

## Consequences

仓储变更影响命令夹具及备份／schema 校验，须保持回执原子性与短事务行为。当前 Linux 机器不能原生执行 Windows；提供 CI 是交付物，不等于平台验收通过。新增内部接口仍不冻结。

## Verification results

`npm run verify:f1 -- --go /workspace/work/toolchains/go/bin/go` 通过：启用 race 的 296 个测试／子用例，失败及跳过均为 0；vet、Linux amd64 构建、Windows amd64 程序构建及全部 Windows 测试包交叉编译均通过。运行由[证据索引](../../../evidence/f1/index.json)指向。另用真实 CLI 验证失败迁移重放保持 failed，以及五类配置／存储碰撞均在生成文件前拒绝。

最终复核还修复领域 writer 借用期：已借 writer 在 `Command.Commit` 返回时立即失效，早于 Host 保存回执。before-commit 回归拒绝迟到写入，并核对业务事实与回执一致。`sqlite.FileURL` 修正 Windows 盘符落入 URI authority 及转义问题；跨平台盘符向量和真实特殊字符 SQLite／快照路径已在 Linux 验证通过。

Windows 原生仍为 **not-run**：在 Linux 实际调用其入口，正确返回退出 2／blocked。提供 CI 和交叉构建不能关闭 A02-05／A04-04／平台原生验收。ARM64 继续暂缓。本记录覆盖已交付修复与测试基础设施，不宣称尚待执行的原生验收完成。

2026-11-12 提交前检查清理嵌入迁移 SQL 的末尾空行，并刷新完整回归与手工 CLI 证据；296 个测试／子用例及五项检查再次全部通过。此前证据保留。

首次远端 CI 还暴露既有 F0 工作流解析错误：job 级 env 不能使用 runner.temp。现改为前置 step 从 RUNNER_TEMP 写入 GITHUB_ENV，三个临时路径不变，F0 实验代码及历史判定不变。

Windows 首次原生执行已通过全部必需管道／ACL／业务闭环用例，但发现备份测试把规范化小写路径与原始大小写直接比较，现让期望值使用生产相同的规范化。Windows checkout 还把源码转为 CRLF，现通过 .gitattributes 显式统一文本为 LF，并由两个证据运行器记录该文件，避免嵌入迁移 SQL 与源码摘要随操作系统漂移。不改变存储 schema 或验收阈值。

2026-11-12 已完成当前 amd64 范围的远端验证：[F1 CI 43073428294](https://github.com/molicherry/Fons/actions/runs/43073428294) 通过 Linux 296 与 Windows Server 2022 原生 279 个测试／子用例，失败和跳过均为 0，五项必需 Windows 用例全部通过。原始报告、源码摘要及产物来源由证据索引保留并固定至 b5f5712。上文 Windows not-run 描述的是仅完成本地验证时的阶段。[F0 CI 43073428018](https://github.com/molicherry/Fons/actions/runs/43073428018) 的真实 Linux 实验也已通过；暂缓的 Windows arm64 用例继续使结果保持 linux=passed／global=blocked。
