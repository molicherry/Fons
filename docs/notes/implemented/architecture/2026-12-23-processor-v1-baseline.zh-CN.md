# Agent Note: processor/v1 版本化兼容基线

Status: implemented

[English](2026-12-23-processor-v1-baseline.md) | 简体中文

## Problem

[处理器设计](../../../detailed-design/plugins.zh-CN.md)和信封 Schema 规定了方向与能力。Host 校验、具体导入、错误路径、业务值约束和跨语言回归仍须按 AR03、AR06、AR10～AR12 与 A06 对齐兼容边界。

## Decision

对当前实测的 amd64 范围固定 processor/v1 线协议，明确协议和 WASI 导入、传输码、JSON 约束、资源上限与固定向量。用独立插件和 Schema 夹具核对正式运行时，覆盖冷实例化、异常信封和内存上限。SDK、业务 Schema、安装器、分发与暂缓平台分别判断。

两次 Windows 原生运行的普通时钟都把新实例创建耗时记为零微秒。测试程序改用 Windows 性能计数器单独测量编译和实例化，拒绝无法测得的样本。端到端客户端计时与生产 Host 保持不变。

[Wasm 调用成本](../../../design.zh-CN.md#102-wasm-调用成本)还要求区分校验、转换和 CPU 计算。对同一组 Go 业务规则，分别用原生 Go 和正式 Wasm 调用路径执行一段和三段处理。分别使用 64 和 4,096 字节输入，并发为 1、4、8。每项先预热 10 次，再计时 100 次。每项和进程内存峰值都须满足原 F1 数值门槛，另行执行端到端 Host 验收。各组使用新进程，Wasm 每段独立编译，每次执行都使用新实例。成本对照不启用竞态插桩。夹具、计时代码和资源探测都不进入交付程序。

## Alternatives considered

仅固定 Schema 摘要会漏掉内存与查询语义。冻结所有实现细节会把协议绑到单一编译器。没有版本的导入清单可能无意中扩大能力。

## Verification

[原生验收](../../../f2a-acceptance.zh-CN.md)在 Linux 和 Windows Server 2022 的 amd64 上使用 Go 1.26.0 与 wazero v1.12.0。[独立插件](../../../../examples/processors/compat/main.go)实际调用四个查询函数，完成 UTF-8、int64 和 base64 往返，并拒绝超长字节。两端插件与初始内存摘要相同。Schema 校验接受 18 份合法报文，拒绝 15 份反例。运行时覆盖六个传输错误、取消、隔离、严格信封校验、准确导入和资源边界。

每个平台的 72 组直接调用和三轮端到端验收均满足既定门槛。冻结的[机器配置](../../../contracts/processor-v1.abi.json) SHA-256 为 `7ad2b0be8e92a8bf98895289918fe09851ecb22378817ffd36701f34322a9567`。[线协议兼容范围](../../../processor-v1.zh-CN.md)为这两个 amd64 目标。公共 SDK 和四目标验收仍待完成。

## Consequences

严格校验会拒绝以往可能被接受的畸形程序。未来不兼容的变更需要新的 ABI 标识。插件源文件和配置摘要用于防止意外漂移，不能用于认证发布者。
