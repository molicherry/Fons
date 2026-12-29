# Agent Note: F0 PostgreSQL 并发探针在关闭连接前等待工作协程退出

Status: implemented

[English](2026-12-29-f0-worker-cleanup.md) | 简体中文

## Problem

[首次合入主分支的 Linux 验收](https://github.com/molicherry/Fons/actions/runs/52491553134)在序列化冲突后关闭第二条写连接时触发 pgx 异常。工作协程可能先发出结果，再执行延迟回滚。协调方若从屏障提前退出，也可能关闭仍在使用的连接。

## Decision

工作协程独占借用的 pgx 连接，完成清理后再发布结果。协调方在所有退出路径先取消并等待全部工作协程，再释放自身资源。保持[原 PostgreSQL 实验](../../implemented/architecture/2026-11-02-f0-acceptance-repairs.zh-CN.md)及验收条件不变。

## Alternatives considered

改成无缓冲发送依然先于延迟回滚，且会在协调方提前退出后阻塞。仅重跑工作流会保留竞态。

## Consequences

[四组并发实验](../../../../prototypes/f0/p1-ownership/concurrency.go)共用同一退出流程。启动前先读取后端 PID。每个协程只写一个结果，缓冲区能容纳所有结果，提前退出时先取消再等待协程，避免双方互等。回滚仍使用原有的一秒超时。变更仅影响探针和测试，未改变运行时、依赖或验收预算。

## Verification

在 Linux amd64 的 PostgreSQL 17.12 上，修复前用 `go build -race` 构建的探针首次运行就在第二个写事务回滚与连接关闭之间报告数据竞态。修复后连续 10 次独立运行均通过全部 9 项，序列化冲突均为 `40001`，没有遗留本轮测试的 schema。使用真实数据库的 `go test -race -count=1 ./p1-ownership`、`go vet ./p1-ownership` 和 `go mod verify` 通过。[工作协程与屏障回归](../../../../prototypes/f0/p1-ownership/main_test.go)在竞态检测下重复 100 次通过，覆盖延迟清理、提前取消和无人读取结果。GitHub 上的 PostgreSQL 16.14 采用独立验收记录。
