# Agent Note: 跨恢复边界重启 PostgreSQL

Status: implemented

[English](2026-12-24-postgres-restart.md) | 简体中文

## Problem

A11 要求区分 SQL 恢复不全和发布响应丢失。断开一条连接能验证锁丢失。此时另一数据库和整个实例仍在运行，无法验证 PostgreSQL 崩溃恢复后哪些事务会保留。

## Decision

在 Linux amd64 上新建私有数据目录和套接字目录，启动 PostgreSQL 17.12 子进程。关闭 TCP，启用同步提交、整页写入和 fsync。使用两个数据库和私有 Redis 事实服务。仅在维护停点向该子进程发送 SIGQUIT。等待退出后从原目录重启，确认 WAL 恢复并检查两个数据库，再尝试激活副本。与计时负载分开运行。

## Alternatives considered

正常停机会对整个实例执行检查点。中断共享服务会影响其他用户。单会话测试仍用于验证独立断连。

## Verification

Linux amd64 [实例测试](../../../../internal/workspace/recovery_cluster_linux_test.go)连续两轮通过竞态检查，每轮立即停机八次。每个停点均在 PostgreSQL 17.12 日志中核实立即关机和自动 WAL 恢复。首版测试工具误以为退出码应为非零。该版本处理 SIGQUIT 后以零退出，因此要求核对这两条日志。提交前两个目标均空。只提交附加库时，仅其记录和回执保留。两个 SQL 库均提交后，可以通过新连接核验副本。中断回读会话会阻断发布。两种最终标记发布后丢失的响应均已核清。仅换新目录不能复用已占用的服务。原部署和全新副本均返回两条 SQL 回执及尚未接管的 Redis 回执。可用[复现程序](../../../../tests/f3/restart.py)在负载套件之外单独运行。

## Consequences

该检查覆盖本地文件系统上的服务进程故障，无法证明硬件掉电、异地复制或备用节点提升的行为。测试禁止使用外部指定的数据目录、进程标识或数据库端点。
