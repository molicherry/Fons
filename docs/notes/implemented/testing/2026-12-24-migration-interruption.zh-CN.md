# Agent Note: 在真实所有者迁移期间中断

Status: implemented

[English](2026-12-24-migration-interruption.md) | 简体中文

## Problem

[A11-01](../../../acceptance-spec.zh-CN.md)要求验证迁移锁、兼容性和中断。脚本返回 SQL 错误无法覆盖 DDL 后进程退出，或事务外步骤完成后连接丢失。[DATA-10](../../../detailed-design/data-execution.zh-CN.md)要求此类步骤单独声明进度。

## Decision

在真实编译内置的迁移路径中，让 SQLite 子进程在一条 DDL 后退出，并在 PostgreSQL 迁移等待已知关系时中断。争用迁移槽，用新连接核查台账与结构，按原清单重试，并测试所有者、方言、校验和及代际不匹配。仅在可选恢复构建标签下运行测试。

交付的应用只采用事务性 DDL。所有命令和插件均不接收任意 SQL。使用独立的 PostgreSQL 所有者测试样例验证 `CREATE INDEX CONCURRENTLY`，包括已提交的运行检查点、独立锁、完整的索引定义与有效性核对，以及会话终止后的重查。覆盖执行和对账分支，包括同名异构索引。结论仅适用于此样例。

## Alternatives considered

在空的离线目标强加在线索引迁移会引入不必要的结构复杂度。假定已回滚或仅凭同名认定成功会破坏未完成步骤的唯一证据。

## Verification

[SQLite 进程测试](../../../../internal/storage/sqlite/migration_cut_test.go)在竞态检测下连续三次通过。第二连接得到 SQLITE_BUSY，执行 DDL 后以 86 退出，只留下版本 1，重试相同版本 2 只生效一次。[PostgreSQL 测试](../../../../internal/storage/postgres/migration_cut_test.go)在竞态检测下连续六次通过，锁和业务行符合预期。SQLite 方言与错误事务模式的索引创建均被拒绝（42601 和 25001）。[所有者样例](../../../../internal/storage/postgres/migration_step_test.go)分别在索引创建前后丢失持锁会话，运行检查点仍在，接管后完成对账。键不同和无效唯一索引均未就绪，已确认的物理索引被同定义替换后同样被拒绝。原生验收驱动要求全部六条观测。

## Consequences

只使用一次性数据库，仅终止样例自己的会话。操作系统崩溃、任意脚本、MySQL、在线升级运行中的 Host 和通用非事务迁移均不属于本次声明。
