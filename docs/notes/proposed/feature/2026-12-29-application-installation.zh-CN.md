# Agent Note: 离线迁移并验证后再切换应用安装

Status: proposed

[English](2026-12-29-application-installation.md) | 简体中文

## Problem

[私有发行](../../../f4-release.zh-CN.md)支持暂存归档，缺少无编译器部署机上的应用生命周期。仅凭修订号不能授权替换程序。

## Proposal

使用独立本地安装器、可信包摘要、有界文件清单、私有存储和排他操作锁。在同卷创建全新副本，核对程序及数据身份，初始化或在已关闭的副本上推进一级，验证重启、刷盘并原子发布选择。保留回退点。数据变化后要求明确对账。卸载保留数据和用户配置。遵守 [AR01、AR09 和 AR11](../../../architecture-constraints.zh-CN.md)。

仅通过 `run --root DIR -- ...` 转发可选应用参数，在安装器控制的参数后给子进程插入明确的选项结束标记。探测进程不接收客户端输入。验证无法覆盖数据库和迁移选项。

[首轮 Windows 验收](https://github.com/molicherry/Fons/actions/runs/52457116387)在首次 Web 升级时停止。普通副本继承父目录 ACL，冻结的 Web Host 要求受保护的 DACL。逐层为 Web 目录重建属主与 SYSTEM 权限，核对复制双方，保留原有权限检查。

## Alternatives considered

原地安装节省空间，但会失去配套的回退点。自动删库或静默降级违反所有权及回执规则。

## Acceptance criteria

在 Linux 与 Windows amd64 环境无编译工具运行安装、重启、升级、回退、卸载和原包重装。检查损坏、版本错配、陈旧期望、活跃写入者、中断和升级后变化。独立重建私有候选版。继续关闭公开晋级。

## Risks

信任操作人和应用代码。仅支持规定大小的本地卷副本。不承诺生产密钥、物理断电或通用多存储恢复。
