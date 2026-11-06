# Agent Note: F0 风险原型放在可删除的原型目录

Status: implemented

[English](2026-10-31-f0-risk-prototypes.md) | 简体中文

## Problem

Fons 最初只有设计基线。F0 需要 PG 所有权、真实 Go/WASI、独立 React 插件与 Windows arm64 原生执行的小型可执行实验。原型结果不能与框架、SDK 冻结或平台支持声明混为一谈。

## Decision

一次性实现继续放在 `prototypes/f0`，不预建产品源码骨架。Go 实验共享锁定模块；Web 插件是分别构建的项目，使用锁定工作区。Windows arm64 原生执行是独立前置条件。

首轮实现结果在 Git 的 `02f6259` 中保留为历史；该版本已替换最早自定义的 WASI 信封。后续验收修复见 [F0 修复记录](2026-11-02-f0-acceptance-repairs.zh-CN.md)和[执行指南](../../../f0-prototypes.zh-CN.md)。旧的顶层证据 JSON 不得当作新运行引用。

新执行分别记录用例状态、原始报告、命令日志、源码／规范／依赖锁身份和制品摘要。可用 Linux 检查与 Windows 原生资格验证分开判定，Linux gate 通过不能提升 blocked 的原生项。

## Alternatives considered

把一次性实验放进 `core`、`storage` 或公共 SDK 会使尚未实现的产品边界看似已交付。先完成全部框架再做实验会推迟 F0 必须回答的问题。隔离的辅助进程、受控查询和小型 HTTP 夹具足以提供所需观察。

模拟与交叉编译有用，但不能回答 Windows arm64 原生运行问题，因此不能关闭该项。

## Consequences

实现未冻结时，共享原型目录仍然适用。[候选记录](../../../../prototypes/f0/candidates.json)区分选定版本／最低 OS 与已验证支持。核心／SDK 许可及完整依赖清单仍需关闭 O02。

历史编译器版本不一致不再用作当前证据：新测量使用经过摘要校验的官方 Go 1.26.0 归档。新报告记录实际编译器，而非从 `go.mod` 推断。

原生运行、发布持久性验证、最低版本资格或许可输入缺失时，F0 仍未关闭。单一 PG／浏览器／OS 组合的结果不代表完整 F3 资格验证。

## Verification

使用 `prototypes/f0/evidence/index.json` 指向的新运行，并保留完整制品目录。实际检查见修复记录。本次未修改归档笔记或归档清单。
