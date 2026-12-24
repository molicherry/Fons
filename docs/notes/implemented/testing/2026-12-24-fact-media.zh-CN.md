# Agent Note: 验证整机中断后的 SQL 与 Redis 协同恢复

Status: implemented

[English](2026-12-24-fact-media.md) | 简体中文

## Problem

仅重启 Redis 进程可能保留内核缓存中的已确认数据。既有[存储测试](2026-12-24-recovery-media.zh-CN.md)覆盖 SQLite 工作区。两者均未在 SQL 数据与恢复标记所用的易失存储模型上验证 AOF。

## Decision

在无网络的 Linux amd64 测试虚拟机中，通过独立 Unix 套接字运行固定版本 Redis。采用实际事实配置、私有目录、独立清单摘要、SQLite 以及已有的显式刷盘测试设备。分别在在线事实写入确认、目标事实提交及最终发布后中断虚拟机。恢复事实时拒绝设备写入。丢弃未刷盘的数据后重启，另在独立副本上验证 AOF 损坏。所有夹具都仅用于测试。

## Alternatives considered

正常停机可能刷新内核缓存。复用在线服务或直接修复残缺日志会改变现场，还可能影响其他数据。

## Verification

[客体测试](../../../../internal/workspace/recovery_fact_media_linux_test.go)和[控制程序](../../../../tests/f3/media.py)使用 Redis 8.0.2，同步 AOF 并禁止载入截断日志。与 SQL 夹具共用 64 MiB ext4 测试盘，三次突然停机均丢弃未刷盘的对照写入。备份后的已确认写入以修订 2 保留下来，隔离恢复该备份仍只有修订 1。两次已提交的目标 AOF 均保留，只有已发布副本通过完整核验。截短的独立 AOF 副本被拒绝。恢复事实期间设备拒绝写入，返回 COMMIT_UNKNOWN，没有启动标记。每个用例均核对未接管状态下的回执、相同操作重放、SQL 数据和全新目标的完整恢复。

## Consequences

只覆盖一种虚拟设备及单节点事实契约。不能据此宣称物理断电或故障转移支持。测试须使用可信二进制，Host 不引入 Redis 或虚拟机依赖。
