# Agent Note: 全新处理器实例的有界线性内存

Status: proposed

[English](2026-12-23-processor-memory.md) | 简体中文

## Problem

[Windows 原生运行 51357309562](https://github.com/molicherry/Fons/actions/runs/51357309562) 的三个处理器串联 p95 达到 244.74 ms，原门槛为 250 ms。每条命令创建三个独立 WASI 实例。线性内存分配和增长可能使垃圾收集进入请求路径。AR10 和 A06 要求明确上限和隔离。

## Proposal

对初始需求为 2 至 4 MiB 的新实例预留最多 4 MiB 的底层容量，只暴露声明长度。在模块自身上限和 Host 的 512 页上限内按需增长。每次调用使用全新内存和全新实例。分配器仅进入可选 Host。

## Alternatives considered

保留运行实例会共享可变状态。为每个提供方预留最大内存会在空闲时占用资源。[三种实验构建的六种顺序](../../../evidence/f2a/processor-memory-20261223.json)测得 p95 中位数分别为原分配器 140.00 ms、四个清零缓冲区 112.57 ms、新实例预留容量 101.48 ms。缓冲池的峰值内存更低，但会保留空闲容量，还需在调用之间可靠清理。

## Acceptance criteria

要求实测负载有收益，验证跨调用与增长后的内存清零、空闲容量上限、竞态检测以及两个 amd64 平台原生兼容。默认构建与该分配器保持独立。

## Risks

锁定的 wazero 版本将此分配接口标记为实验性。增长复制期间可能暂时保留旧分配。运行时清理或分配语义变化时需要重新审查。
