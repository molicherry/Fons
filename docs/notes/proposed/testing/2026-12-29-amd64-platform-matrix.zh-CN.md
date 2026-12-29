# Agent Note: 按配置核定 amd64 系统环境

Status: proposed

[English](2026-12-29-amd64-platform-matrix.md) | 简体中文

## Problem

[发行设计](../../../design.zh-CN.md#section-11)要求列出最低系统和服务。编译目标无法证明实际内核、动态加载器、文件系统、浏览器和数据库。

## Proposal

记录 F3、F4 原生观测所在的精确环境。在 Windows Server 2022 与 Linux 验证独立 Go 调用方和默认 CLI，有条件时增加第二种 Linux 环境。区分已打包字节、原生源码构建与可选服务。每项声明须有对应证据，ARM64 暂缓。

## Alternatives considered

直接采用 Go 版本下限会将 A07、A11、A12 声明扩展至未经验证的系统。单列组件清单会允许随意拼接不同观测结果。

## Acceptance criteria

检查二进制架构、Linux 加载器需求和原生服务器身份。关联运行时、服务、浏览器、依赖和默认体积记录。拒绝锁文件变化、目标错误、更低或未知系统以及未测组合。在运行行为不变的前提下执行 AR09 和 AR12。

## Risks

托管镜像的补丁可能变化。最低实测组合只适用于指定配置。虚拟介质和受控停机无法证明物理断电行为。
