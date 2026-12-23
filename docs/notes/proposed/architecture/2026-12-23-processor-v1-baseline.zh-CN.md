# Agent Note: processor/v1 版本化兼容基线

Status: proposed

[English](2026-12-23-processor-v1-baseline.md) | 简体中文

## Problem

[处理器设计](../../../detailed-design/plugins.zh-CN.md)和信封 Schema 规定了方向与能力。Host 校验、具体导入、错误路径、业务值约束和跨语言回归仍须按 AR03、AR06、AR10～AR12 与 A06 对齐兼容边界。

## Proposal

对当前实测的 amd64 范围固定 processor/v1 线协议，明确协议和 WASI 导入、传输码、JSON 约束、资源上限与固定向量。用独立插件和 Schema 夹具核对正式运行时，覆盖冷实例化、异常信封和内存上限。SDK、业务 Schema、安装器、分发与暂缓平台分别判断。

两次 Windows 原生运行的普通时钟都把新实例创建耗时记为零微秒。测试程序改用 Windows 性能计数器单独测量编译和实例化，拒绝无法测得的样本。端到端客户端计时与生产 Host 保持不变。

## Alternatives considered

仅固定 Schema 摘要会漏掉内存与查询语义。冻结所有实现细节会把协议绑到单一编译器。没有版本的导入清单可能无意中扩大能力。

## Acceptance criteria

运行独立 Go/WASI 命令、四个导入、int64 与 base64 往返、取消、严格反例、资源边界以及原有 F1 负载。当前产品范围要求分别取得 Linux 与 Windows amd64 原生证据。更广的四平台冻结仍待完成。

## Risks

严格校验会拒绝以往可能被接受的畸形程序。未来不兼容的变更需要新的 ABI 标识。插件源文件和配置摘要用于防止意外漂移，不能用于认证发布者。
