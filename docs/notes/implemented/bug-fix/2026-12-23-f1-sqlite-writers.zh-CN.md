# Agent Note: 借用连接前限制 SQLite 写入竞争

Status: implemented

[English](2026-12-23-f1-sqlite-writers.md) | 简体中文

## Problem

F1 Host 允许 32 个命令并发。四个连接可能争用 SQLite 唯一写锁，busy 重试会延迟等待较早的请求，并占用快照读取需要的连接。涉及 A03、A05-04 与 A12。

## Decision

在嵌套事务检查后、从连接池借用连接前，按 Store 串行化本机写入。等待有上限且可取消。保留 WAL 并发读、提交 gate、BEGIN IMMEDIATE、epoch 校验、FULL 持久性和每命令独立事务。确认 COMMIT 后不再执行 ROLLBACK。回执、重试窗口和绑定在一次短快照里读取，写事务内仍重新核验。计算保持在事务外。

## Alternatives considered

单连接也能串行写入，但会把读取阻塞在无关写入之后。延长 busy 等待或扩大连接池仍存在写者竞争并拖慢取消。批量提交会改变原本独立命令的失败范围。

## Verification

新增的竞争测试在 cc58891 上观察到 1 个写入持锁、8 个写入排队时共打开 4 个连接，出现 5 次连接池等待。修复后只有当前写者占用 1 个连接，无连接池等待。持锁者未退出时等待者可超时，WAL 读可推进，panic、回滚和取消不会丢失写入名额。

Linux amd64 上按[不变的预算](../../../../tests/f1/budgets.json)前后[各运行 7 轮](../../../evidence/f1/sqlite-writers-20261223.json)，p95/p99 中位数从 21.91/58.54 ms 降到 7.82/9.81 ms。吞吐中位数从每秒 849 条升至 1,579 条，峰值 RSS 中位数从 18,460 变为 18,720 KiB。每轮零错误，含预热共 210 条记录和 210 条回执。`npm run verify:f1` 通过 298 个测试／子用例的竞态检测、vet、Linux 构建与 Windows amd64 交叉构建。本次未重跑 Windows 原生测试。

## Consequences

进程内限流不能替代物理存储锁或阻止外部写者。排队须遵守 deadline，每条退出路径都须释放名额。共享机器上的分位数会波动。
