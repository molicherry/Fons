# Agent Note: Engineering Rules Do Not Maintain Tool-Specific Adapters

Status: implemented

English | [简体中文](2026-10-30-tool-independent-project-rules.zh-CN.md)

## Problem

The project requirement is for every developer to follow the same rules. Adding entry files for individual harnesses had expanded project rules into maintenance of specific tool adapters, departing from that requirement.

## Decision

The repository removes tool-specific configuration and additional skill wrappers, retaining only the [common engineering rules](../../../development.md), [contribution guide](../../../CONTRIBUTING.md), [shared index](../../../../AGENTS.md), and repository checks. Users are responsible for supplying the rules to their tools. The project maintains neither a client-adapter matrix nor a promise of automatic discovery.

This decision partially supersedes the tool-adapter portion of the [shared engineering rules](2026-10-30-shared-engineering-rules.md). The existing note structure, independent checks, and CI remain valid.

## Alternatives considered

Keeping thin entry points for each tool could reduce manual configuration for some clients, but would introduce maintenance of tool names, configuration syntax, and loading tests. The project does not take on that responsibility.

## Consequences

- Benefit: project rules are independent of specific development tools, reducing maintenance of configuration syntax, versions, and loading tests.
- Cost: users must guide tools that do not automatically read project documents to the rules. The existence of common rules does not mean a tool automatically follows them.

## Verification

Tool-specific rule files and additional skill entry points were removed, and adapter matrices and current-state statements in the README and engineering rules were updated. Before commit, ran `npm run verify-notes -- --base 343cb9d1710aace85e01cbebac5c02c8cf908db0` and checked local document links and diff formatting. That change did not modify the checker or its tests.
