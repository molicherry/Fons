# Agent Note: 演练 Windows amd64 私有交付

Status: implemented

[English](2026-12-29-windows-delivery.md) | 简体中文

## Problem

[首个私有包](../../implemented/feature/2026-12-27-local-candidate.zh-CN.md)覆盖 Linux。`fea5bee` 的 Windows Server 2022 原生冒烟验证了两个应用构建，Windows 上仍缺解包、独立重建、早期调用方和回退验证。遵守 AR01、AR02、AR06、AR08～AR10、AR12。

## Decision

以 F3 已验收的精确版本构建，核对固定的双平台证据索引。工具版本单独记录。复用私有包格式、公开 API 清单、私有 SDK 代理、模板和声明哈希。明确选择两个 Windows 可执行文件，附双语 PowerShell 指南，按原验收参数构建并与 Windows 记录核对默认 CLI 和两种应用构建。运行期不增加依赖或服务。

在 Windows 原生 runner 上复用 E01 和 E08 驱动。使管道读取支持 Windows 句柄。用包内第 4 版运行迁移和回执检查。区分代码库、runner 输出与私有交付，只上传受限的验收元数据。在 Linux 独立复现候选包字节并核对原生摘要后再交付。

## Alternatives considered

交叉构建可比较字节，无法检验 Windows 进程和 SQLite 交接。在公开任务上传 ZIP 会同时分发私有的精简 Go 模块。只为打包工具变更重跑无关负载，会在产品未变时给模板引入新版本。

## Verification

解包前拒绝错误索引、SDK、锁文件、程序、路径、ZIP 类型及声明。保持 Linux 包兼容。打包两次，解压到含空格的新路径，离线无模块替换地重建。验证旧程序摘要、选择中断、无效组合、清理后回执重放、正常退出和保留副本回退。执行包内指南。原生结论限定到实测系统与源码。

[`49f4d43` 的 52425149411 运行](https://github.com/molicherry/Fons/actions/runs/52425149411)在 Windows Server 2022 内部版本 20348 通过。[原生记录](../../../evidence/f4/amd64-preview-20261229/windows.json)与 [Linux 独立复现](../../../evidence/f4/amd64-preview-20261229/windows-cross.json)的 17,825,859 字节归档、两种当前应用构建及九组应用与 SDK 组合一致。默认 CLI 保持 168 个依赖包、7,785,472 字节及原 F3 摘要。两份指南的 PowerShell 命令一致，在含空格路径执行成功。

两种模板构建各通过四项测试。E08 在三次中断后继续选择，各次回退均重新打开保留的原程序与原存储。单独交接还按旧 Windows 诊断的本地替换方式重建旧版，核对其独立摘要，并通过包内程序与新模板重放批次。两种旧程序不能互相代用。F4 制品中仅上传成功的 JSON 记录。

## Consequences

依赖缓存、摘要渠道与目标父目录必须可信。外部效果与切换后写入需另行对账。ARM64 继续暂缓。最低系统版本、签名、许可、公开 SDK 稳定性及公开发行仍待处理。

## First native run

[`d180c1a` 的 52424150062 运行](https://github.com/molicherry/Fons/actions/runs/52424150062)在重建模板且模板测试通过后进入既有 E08 驱动。新调用方漏建了临时存储的父目录，首次打开数据库前即失败。按 F3 调用方式显式创建私有工作目录。Linux 使用包内程序运行同一交接路径，复现了三次升级中断、八个拒绝场景与三次保留副本回退。失败的任务不提供 Windows 通过结论。
