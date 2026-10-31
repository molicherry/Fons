# Agent Note: Shared Rules and Independent Checks Across Development Harnesses

Status: implemented

English | [简体中文](2026-10-30-shared-engineering-rules.zh-CN.md)

## Problem

Fons already had a design and implementation plan, but lacked a shared development entry point for different coding harnesses and a process for recording and validating specific decisions. Installing a skill in one client cannot ensure that other clients or human developers follow the same rules.

## Decision

Project rules are centralized in the [engineering rules](../../../development.md), with [AGENTS.md](../../../../AGENTS.md) as the common entry point. The first version included guidance files for specific tools; that part of the decision has been superseded by [not maintaining tool-specific adapters](2026-10-30-tool-independent-project-rules.md). The repository uses four note states and six classes and provides an independent [Node standard-library checker](../../../../scripts/verify-notes.mjs) and [CI workflow](../../../../.github/workflows/verify-notes.yml). Existing architecture designs continue to report their actual implementation status. This note's implemented status means only that the development rules and checking tools are in place.

The checker distinguishes current-tree digests from an explicit Git baseline. Invalid baselines fail, and rewritten archives or deletion of the archive together with its manifest are detected. After history rewriting, CI fetches missing baseline commits by the event SHA rather than presenting current HEAD as the pre-change state. The checker does not automatically modify notes or repair manifests.

## Applicability

The decisions concerning common rules, note structure, the checker, and CI remain valid. The reasons for adding thin entry points in the alternatives below, and the tool-entry checks in the initial verification, are retained as the historical decision basis. They are no longer current implementation requirements.

## Alternatives considered

- Install the complete upstream skill directly: this would reuse templates, scripts, and the dashboard. However, installation does not automatically configure other tools or CI; the pinned version lacks the license file linked from its README, and its baseline-error handling also needs revision. The project therefore independently implemented its rules and necessary checks.
- Write only one AGENTS.md: this gives a simple entry point with low maintenance cost. Thin entry points were originally added for clients that do not read that file. A later decision corrected that adapter choice; the conclusion that one entry point cannot replace independent structural checks remains valid.

## Consequences

- Benefit: different clients and human developers share the same rules and a common check for structure, links, and archive integrity, without user-level skill installation or third-party npm execution dependencies.
- Cost: development checks require Node.js 22+, and the checker and common rules need maintenance. The former tool entry points were removed when the adapter decision was corrected. Development checks are not Go backend runtime dependencies.
- Limitations: the project does not guarantee that a tool automatically reads the rules. Checks do not determine whether important changes were left unrecorded, alternatives are truthful, or business implementation is correct. A CI file does not mean a required check has been enabled in repository settings.

## Verification

Ran `npm run test:notes` on Node.js 24.19.0; all 17 tests passed. Coverage included valid notes, empty content, invalid paths/dates, code examples, directory symlinks, malformed manifests, recomputed archive digests, deletion of the entire archive directory, and invalid baselines. The ordinary sandbox prohibited Node child processes, so the original command was run in an execution environment allowing child processes; relevant tests were not skipped.

At initial delivery, ran `npm run verify-notes -- --base dd6d4bbf8a4d4bf852551a84efc906c90f8ecbb6`, using the design commit before that change as the baseline. Common rules, entry points, and templates were checked for local links and formatting at that time; results concerning tool entry points describe only that historical state. Client-loading acceptance is no longer maintained. GitHub workflow execution and mandatory merge configuration are still reported separately.
