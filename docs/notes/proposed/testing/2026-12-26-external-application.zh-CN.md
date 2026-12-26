# Agent Note: 从独立应用评估 F3

Status: proposed

[English](2026-12-26-external-application.md) | 简体中文

## Problem

现有[验收用例](../../../acceptance-spec.zh-CN.md)覆盖 Host 行为、存储和独立构建的插件。[无界面模块](../../../../examples/headless/module.go)直接导入私有包，`fons.dev/fons` 以外的工程无法用它证明应用装配能力。CLI、浏览器和 WASI 客体各自只证明了对应接口。

## Proposal

以 E01～E08 追踪一个独立发版应用的证据。保留 A01～A12 的测试、故障控制点、限额和结论。每项适用结果关联实际应用、契约、版本、构建和负载。只对原驱动无法证明的可观察差异增加检查。在 F3 先验证最小可用装配契约，再于 F4 冻结和分发 SDK。保持默认构建轻量。

## Alternatives considered

每个示例重跑一套单独编写的故障测试，便于查找结果，但夹具重复，阈值容易分叉。用可访问私有包的仓内示例可以简化准备工作，却会掩盖公开接口缺失。

## Acceptance criteria

建议必测 E01、E02、E03、E05、E07、E08。E04 和 E06 按执行前声明的能力必测。缺少前提记为 `blocked`，具备前提尚未执行记为 `not-run`。区分客户端、模块与完整应用的身份。检查调用方的导入、依赖锁和实际运行的程序。只有输入和断言一致时才复用原观测。

## Risks

不同存储槽位可验证进程间隔离。同槽位并发写入和进程内嵌入多个 Host 需另有设计依据。不得以可选能力为由略过必测项。现行设计允许按需选择接入协议和身份提供方。

## Verification

已核对[架构约束](../../../architecture-constraints.zh-CN.md)对 SDK 契约与 Host 实现的分工，以及[实施计划](../../../implementation-plan.zh-CN.md)在 F4 交付 SDK 的安排。当前已有独立处理插件项目和 Web SDK。公开 Go 装配契约与独立构建的应用仍待补齐。本文仅记录建议。
