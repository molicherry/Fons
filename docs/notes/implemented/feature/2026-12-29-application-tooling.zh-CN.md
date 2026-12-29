# Agent Note: 使用固定的离线工具包开发独立应用

Status: implemented

[English](2026-12-29-application-tooling.md) | 简体中文

## Problem

[Go 预览冻结](../../../f4-freeze.zh-CN.md)已支持在框架外消费模块，但开发者仍要自行准备代理、选取版本和组装样例。

## Decision

将[脚手架设计](../../../design.zh-CN.md#section-12)实现为独立 Go 模块和开发程序，生成最小、无界面、Web 和处理器项目。用固定的完整 SDK 与隔离模块缓存离线构建，提供编译、测试、运行、诊断和打包。复用处理器 ABI 与 React 制品锁。默认 Host 不新增依赖。

## Alternatives considered

将命令并入默认运行时会让所有安装携带开发工具。依赖本地替换会掩盖 E01 的校验和与导入错误。

## Verification

[原生报告](../../../f4-apps.zh-CN.md)记录 `ec4fbef` 在 Debian 13、Ubuntu 24.04 和 Windows Server 2022 amd64 通过。各次运行均生成四个独立项目、复现归档、拒绝十种非法创建请求并验证 Go、React 和处理器组合。实际 F2a Host 调用了生成的处理器，浏览器验证了原始和修改后的编辑器。默认程序分别与此前各平台摘要一致。开发工具和锁定文件代理独立于部署运行包。详见[开发指南](../../../f4-tools.zh-CN.md)。

## Consequences

私有 SDK 和预构建 Web 资源的兼容范围有限。开发需要固定的 Go 编译器。分发权和 ARM64 仍未关闭。
