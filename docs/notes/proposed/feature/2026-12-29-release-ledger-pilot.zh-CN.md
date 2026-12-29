# Agent Note: 用真实工作流记录试点发行验收台账

Status: proposed

[English](2026-12-29-release-ledger-pilot.md) | 简体中文

## Problem

独立业务应用需要在示例契约之外验证[应用装配](../../../go-preview.zh-CN.md)对版本化决定与审计历史的支持。

## Proposal

以公开 SDK 建立独立发行验收台账，导入 Fons 真实 CI 标识和摘要，不收集凭据。复核、权限、操作回执、状态变更约束和迁移归应用所有。台账复核无权触发发行或部署。

## Alternatives considered

另写模拟笔记只能重复既有 E01，缺少不同的业务流程。直接迁移生产系统会越过 [Talus 边界](../../../design.zh-CN.md#section-15)。

## Acceptance criteria

用上一轮 F4 证据运行试点。按外部开发者的工具流程验证授权、陈旧写入、重放、迁移、重启、回退保护和用户数据保留。

## Risks

本试点是本地工程记录，不能认证任意远端 CI 状态或取代生产审批。
