# Agent Note: 按配置核定 amd64 系统环境

Status: implemented

[English](2026-12-29-amd64-platform-matrix.md) | 简体中文

## Problem

[发行设计](../../../design.zh-CN.md#section-11)要求列出最低系统和服务。编译目标无法证明实际内核、动态加载器、文件系统、浏览器和数据库。

## Decision

记录 F3、F4 原生观测所在的精确环境。在 Windows Server 2022 与 Linux 验证独立 Go 调用方和默认 CLI，有条件时增加第二种 Linux 环境。区分已打包字节、原生源码构建与可选服务。每项声明须有对应证据，ARM64 暂缓。

Ubuntu 24.04 原生结果与 Debian 的程序摘要不同，两端源码、Go 版本、程序体积及有序包图均相同。对比两个系统的编译归档内容，分别观察使用 cgo 的包、依赖这些包的上层包及其余包。只关闭 cgo 增设对照构建。保留原发行参数、摘要及负载门槛。对照程序不得用于部署。

另存诊断索引并关联原生报告。离线核对各平台的两个原始程序摘要，拒绝对照程序发生变化或 cgo 依赖链以外出现差异。分支上产品输入、F3 或 F4 基础检查发生变更时重新核对发行证据。

复用已有 F3 虚拟机输入单独检查另一版本内核。用全新虚拟 ext4 卷和 Linux 私有包程序启动两次，验证正常卸载、冷启动后仍可获取原回执和数据。使用临时非特权应用身份和隔离凭据。本项补充检查不降低原生内核下限，不予核定物理介质或新增发行配置。

## Alternatives considered

直接采用 Go 版本下限会将 A07、A11、A12 声明扩展至未经验证的系统。单列组件清单会允许随意拼接不同观测结果。

## Verification

本轮[支持矩阵](../../../f4-support.zh-CN.md)记录九项精确的 amd64 配置。Windows Server 2022 内部版本 20348 与 NTFS、Ubuntu 24.04 的[原生调用方](https://github.com/molicherry/Fons/actions/runs/52442317256)通过，Debian 13 同样通过。仅 Debian 和 Windows 复现了各自的私有包程序。默认依赖图在 Linux 和 Windows 分别保持 151 和 168 个包。离线检查拒绝服务版本变化、跨环境拼接及未测配置。服务证据复用原始 F3 记录。

两个 Linux 程序均要求 `GLIBC_2.34`。在 6.18.64 内核的[隔离用户空间](../../../evidence/f4/amd64-review-20261229/userspaces.json)中，AlmaLinux 9.9 和 Ubuntu 22.04 完成 CLI 帮助和笔记写入、重启。Debian 11 的 glibc 2.31 无法加载两个程序。首次断言预期小写文本。核对原有所有者变换后确认正确值为 `TRIAL`。复测同时核对写入和重读值，两个程序均未改动。

[编译对照](../../../evidence/f4/amd64-builds-20261229/index.json)分别复现两端原程序，四个 Go 工具一致。直接使用 cgo 的两个包编译归档不同。其余独立的 138 和 140 份归档以及两个对照程序分别一致。[离线测试](https://github.com/molicherry/Fons/actions/runs/52446456135)另行拒绝对照程序改动、独立包分组变化以及将诊断字节标为可发行。构建环境还有其他差异，不能单独归因于某个 C 编译器版本。

两块全新 ext4 磁盘独立生成相同的[虚拟机启动结果](../../../evidence/f4/amd64-guest-20261229/reboot.json)。Linux 6.12.117 与 glibc 2.41 在冷启动后返回相同回执，记录仍为修订 1。配置匹配器拒绝把这一组合声明为原生交付环境。`19abb71` 的 Windows [工作区回归](https://github.com/molicherry/Fons/actions/runs/52444095874)通过 SQLite 和 PostgreSQL 生命周期、SCM 停机、锁释放、跨账户拒绝及 14 项应用检查。

另行在命令行匹配全部 9 项配置，拒绝 19 项缺失字段、重复键、混用或未经测量的声明。拒绝时均未生成请求的输出。Linux 与 Windows 资源表已与 F3 两类控制程序的报告和[测试机要求](../../../../tests/f3/budget.json)核对。部署容量仍须在目标环境复核。

## Consequences

托管镜像的补丁可能变化。最低实测组合只适用于指定配置。虚拟介质和受控停机无法证明物理断电行为。
