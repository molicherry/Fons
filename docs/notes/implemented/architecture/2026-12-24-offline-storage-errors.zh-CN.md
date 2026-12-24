# Agent Note: 识别发布前的离线存储故障

Status: implemented

[English](2026-12-24-offline-storage-errors.md) | 简体中文

## Problem

Linux 64 KiB 文件限制演练安全失败，但只返回 request.internal，无法区分空间、文件限制与介质报错。最终发布同步失败时文件名可能已经可见，需要不同处理。

## Decision

仅在可选离线工具中，将封装的系统存储错误归为脱敏的存储限制与 I/O 原因。提示先排除故障再重新尝试。所有权丢失、提交不确定和明确的验证错误优先。没有证据的错误仍按通用方式处理。默认协议不变，不返回路径、密钥、文件名或驱动细节。

## Alternatives considered

返回原生异常可能暴露部署细节。将所有失败都标为可以重试，容易导致复用已有目标或误信发布结果。

## Verification

[平台测试](../../../../internal/workspace/recovery_errors_test.go)覆盖封装及合并后的错误、私密路径、通用错误回退、所有权丢失和提交不确定。[虚拟机演练](../../../../tests/f3/media.py)在暂存阶段耗尽 ext4 时返回 `RESOURCE_EXHAUSTED`，设备写入报错时返回 `NOT_READY`。发布最终标记时同样两种故障均返回 `COMMIT_UNKNOWN`。每次重启均成功核验和重新恢复。这些映射只适用于底层原因可见的情况。

## Consequences

驱动可能转换或隐藏操作系统错误。工具不能因为没有错误证据就推断介质健康。

## A11 / PostgreSQL

在暂存、两个数据库提交之间和发布之前中断会话或服务时，操作均会停止。初版在连接关闭后只报告 `INTERNAL`，无法指导恢复。失败时在释放预留的 pgx 连接前检查连接状态。会话不可用时报告 `NOT_READY`、`recovery.sql-session` 和 `after-change`。禁止重连后续写失败事务，也不把普通文件结束错误推断为数据库故障。保留提交结果不明、取消和明确完整性错误的优先级。继续前须另行核验或使用空白目标。
