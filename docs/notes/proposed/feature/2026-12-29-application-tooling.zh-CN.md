# Agent Note: 使用固定的离线工具包开发独立应用

Status: proposed

[English](2026-12-29-application-tooling.md) | 简体中文

## Problem

[Go 预览冻结](../../../f4-freeze.zh-CN.md)已支持在框架外消费模块，但开发者仍要自行准备代理、选取版本和组装样例。

## Proposal

将[脚手架设计](../../../design.zh-CN.md#section-12)实现为独立 Go 模块和开发程序，生成最小、无界面、Web 和处理器项目。用固定的完整 SDK 与隔离模块缓存离线构建，提供编译、测试、运行、诊断和打包。复用处理器 ABI 与 React 制品锁。默认 Host 不新增依赖。

## Alternatives considered

将命令并入默认运行时会让所有安装携带开发工具。依赖本地替换会掩盖 E01 的校验和与导入错误。

## Acceptance criteria

在 Linux 和 Windows amd64 上从 Git 目录外构建。验证四种模板、名称与覆盖拒绝、模块身份、鉴权、Web 使用、实际处理器准入、离线构建和默认体积。输入未变化的 A、E 用例复用原有检查。

## Risks

私有 SDK 和预构建 Web 资源的兼容范围有限。开发需要固定的 Go 编译器。分发权和 ARM64 仍未关闭。
