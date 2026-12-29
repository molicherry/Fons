# Agent Note: 离线核对生产发行条件

Status: implemented

[English](2026-12-29-production-release-controls.md) | 简体中文

## Problem

[私有发行](../../../f4-release.zh-CN.md)演练了恢复，未授予生产分发权。布尔标志和预览签名无法证明正式来源和切换安全。

## Decision

把发行策略绑定到已复核的 SDK、平台和依赖证据。规定不可变晋级、独立审批、密钥生命周期、安装、回退和事故处理责任。使用测试密钥独立演练，继续关闭真实公开晋级。

## Alternatives considered

发布测试签名候选或依赖可编辑的批准标志会绕过 AR09 和 AR12。添加联网发布器会带来不需要的凭据和依赖。

## Verification

[生产规范](../../../f4-production.zh-CN.md)和[离线复核](../../../../tests/qualification/review.py)分别使用固定的发行与资格索引。复现的私有清单仍为 `78fe894abf52415492fef8fd230a2d1452328bde906291f7c943fa2e1acca006`。两份原始 CI 归档和已存观测一致。10 组评审测试及原有 6 组包测试通过。向已测目录写入报告会破坏精确清单，现已拒绝此类路径、目录别名及已有文件。

两个临时签名角色在[演练](../../../../tests/qualification/drill.py)中完成同一实测对象的选择、撤回和恢复。15 项反向测试通过。公开检查列出七项未满足条件并拒绝写入发行文件。独立干净检出重跑指南并生成一致的完整报告。[分支检查](https://github.com/molicherry/Fons/actions/runs/52444096034)验证了已存证据和拒绝行为。该演练未实现在线状态、正式签名或生产发布操作。

## Consequences

将五个私有文件作为整体保留，每次演练前重新核对。[`6fd998b`](https://github.com/molicherry/Fons/commit/6fd998b30a4d495f1b4cffcca32d56f68239c8b8) 独立离线重建后重现了五份文件及完整评审报告的全部字节。[离线 CI 检查](https://github.com/molicherry/Fons/actions/runs/52447392407)同样通过。

操作者需要提供独立可信时间、信任来源和发行状态。测试密钥无生产权限。物理恢复和 ARM64 仍待解决。
