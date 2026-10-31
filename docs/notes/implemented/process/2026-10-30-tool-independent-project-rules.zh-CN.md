# Agent Note: 工程规范不维护具体开发工具的适配层

Status: implemented

[English](2026-10-30-tool-independent-project-rules.md) | 简体中文

## Problem

项目要求是让任何开发者遵循同一规范。此前为各 harness 增加入口文件，把项目规则扩展成了具体工具的适配维护，偏离了这一要求。

## Decision

仓库删除工具专属配置及额外 skill 包装，仅保留[公共工程规范](../../../development.zh-CN.md)、[贡献指南](../../../CONTRIBUTING.zh-CN.md)、[通用索引](../../../AGENTS.zh-CN.md)和仓库检查。使用者负责将规范提供给所用工具，项目不维护客户端适配矩阵或自动发现承诺。

本决定部分取代[共享工程规则](2026-10-30-shared-engineering-rules.zh-CN.md)中的工具适配部分；原有笔记结构、独立校验和 CI 继续有效。

## Alternatives considered

保留各工具的薄入口可以减少部分客户端的手动配置，但会引入工具名、配置语法和加载测试的维护责任；项目不承担这一职责。

## Consequences

- 收益：项目规则与具体开发工具脱离，减少配置语法、版本和加载测试的维护责任。
- 代价：不自动读取项目文档的工具需要使用者自行引导读取；公共规范的存在不代表工具会自动执行。

## Verification

工具专属规则文件和额外 skill 入口已删除，README 与工程规范中的适配矩阵和现状声明同步清理。提交前运行 `npm run verify-notes -- --base 343cb9d1710aace85e01cbebac5c02c8cf908db0`，并核对本地文档链接与差异格式。本次不修改校验器及其测试实现。
