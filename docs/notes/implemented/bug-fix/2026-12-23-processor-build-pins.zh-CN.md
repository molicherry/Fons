# Agent Note: 在 Git 外复现本地处理器的发布摘要

Status: implemented

[English](2026-12-23-processor-build-pins.md) | 简体中文

## Problem

Go 默认把仓库修订、时间和工作区修改状态写入本机构建的 Wasm。即使示例源码相同，提交无关文件后也会得到不同的发布摘要，影响 A07 追溯与导出源码的对照。

## Decision

示例及 WASI 测试构建使用 `-trimpath -buildvcs=false`。从单独导出的工程文件重新构建三份基准制品，核对发布摘要。发布标识仍覆盖完整性清单的原始字节。

## Alternatives considered

信任文件名或在计算摘要时跳过构建元数据会削弱获批字节与安装代码的绑定。只记录 Git 状态无法覆盖导出源码的场景。

## Verification

[复测](../../../evidence/f2a/pinned-linux-amd64-20261223.json)确认工作区和导出副本构建的三份制品逐一匹配。默认版和可选版 Host 的摘要均与[前次记录](../../../evidence/f2a/linux-amd64-20261223.json)相同。360 个测试及子用例、19 项 Host 场景和三组预算验证全部通过。

## Consequences

可复现的本地摘要无法证明发布者获批。源码版本证据须在实例外保留。既有内容标识继续对应原始字节。
