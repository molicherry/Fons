# Agent Note: 集中管理中英文文档

Status: implemented

[English](2026-10-31-bilingual-documentation.md) | 简体中文

## Problem

说明文档此前分散在根目录、隐藏目录和 docs，且只有中文正文。用户要求根目录保留英文 README.md 与 AGENTS.md，其余文档集中到 docs，并提供中英两份。

## Decision

英文 Markdown 使用 `.md`，简体中文使用 `.zh-CN.md`，互加语言链接。根目录两个入口链接 docs 内的中文对应文件。贡献指南、PR 模板、决策记录、模板和完整设计正文均已在 docs 提供双语版本。JSON Schema、SQL 和固定机器报文保持共享，配套说明采用双语。

决策记录移到 docs/notes。校验器要求语言配对且 Status 一致，检查引用与归档完整性，并拒绝残留旧目录。显式 Git 基线仍核对新旧位置的归档清单；旧中文归档文件映射至 .zh-CN.md，同时保留原始字节摘要，目录变化不能绕过历史保护。LF 检出规则也已更新为新笔记路径。

工程规范要求同一变更同步两份正文，保持要求、编号、示例、状态和证据一致。翻译不改变原设计或实现状态。

## Alternatives considered

仅翻译 README 可以减少工作，但不满足所有文档双语要求。在单个文件混排两种语言会增加长篇详设的阅读负担，因此采用两份正文及语言链接。复制 Schema/SQL 会引起契约漂移，因此机器附件继续共享。

## Consequences

所有说明 Markdown 均已具备中英两份，根目录保留两个明确入口，其余集中在公共文档目录。双语维护增加评审工作；配对和链接检查可以发现结构缺漏，不能证明翻译语义准确，契约变化仍须评审。

本篇 implemented 仅指文档目录、翻译与开发检查已经落地，不表示框架实现或运行验收完成。

## Verification

2026-10-31 核对 22 组 Markdown 双语文件、双向语言链接、321 处本地引用、设计标题/表格结构及相同的 57 个验收用例。交叉评审修正了两处插件译文歧义。共享 JSON/SQL 附件与上一设计提交逐字节一致。

`npm run test:notes` 的 22 项测试通过，覆盖缺语言、状态不一致、旧目录拒绝，以及归档迁移/篡改/删除/冲突。`npm run verify-notes -- --base ff7b8db1dac9f7f8a9e5bef3512ec8e4c6566427` 和 `git diff --check` 通过。根目录 Markdown 恰好为 README.md 与 AGENTS.md；本次未执行框架功能或平台验收。
