# Agent Note: 排查 Windows 本地写入长停顿

Status: proposed

[English](2026-12-26-windows-writes.md) | 简体中文

## Problem

GitHub Actions 的账户限制解除后，`6d00409` 的 Windows Server 2022 [处理器作业](../../../../.github/workflows/f2a-processors.yml)进入 A12。[第 2 次](https://github.com/molicherry/Fons/actions/runs/51950540626/attempts/2)和[第 3 次](https://github.com/molicherry/Fons/actions/runs/51950540626/attempts/3)均通过 F1 和 F2a。F3 默认程序均在 `c8-r3-warm` 失败，p95 分别为 420.26 和 294.98 毫秒，限额 250 毫秒。两次各 32 条命令均成功，程序及依赖包摘要与 `1478e69` 一致。两台机器 CPU 不同，仅凭 CPU 采样不能解释长等待。

## Proposal

在同一 runner 上，标准测试结束后使用固定的默认程序对照两个本地固定 NTFS 卷。复用 [A12 客户端](../../../../tests/f3/processors.py)、预置数据、超限输入检查和回执核验。保持 FULL 和原预算。按 ABBA 和 BAAB 顺序创建八个独立存储，1、8、32 并发分别运行完整三组。诊断保留超时批次为失败，效果可确认时继续采集。在 Host 之外单独做短时顺序写入和同步探测。用已有命名管道客户端观测连接、写入及响应区间。仅保存计数、脱敏时间数据和卷角色，排除服务凭据、路径、账户名、机器标识或部署状态。

## Alternatives considered

盲目重试无法识别失败模式。排除预热、给请求限速、放宽阈值或降低同步级别会改变测试。[默认 Host](../../../f1-headless.zh-CN.md) 的大幅调整应有该路径的瓶颈证据。先对照两个卷，结论限定在实测存储。

## Acceptance criteria

要求可执行程序相同，使用不同的本地卷，传输错误立即报告，每个进程运行和重启后各核对 2,017 条效果，并独立测量同步。诊断和原生验收分开。诊断运行不能抵作原生通过。选定的存储配置须单独完整复测，包含重放、重激活、空闲和工作区检查。保留全部失败和平台局限。默认运行时不增加额外负担，ARM64 暂缓。

## Risks

托管 runner 随时间波动，底层存储缓存也会影响延迟。独立同步采样只能说明相关性。runner 临时卷不能用作持久部署存储。ACL 及跨卷检查继续保留两个 NTFS 卷。不修改系统、不停用服务、不改写数据库设置、不发布敏感数据。
