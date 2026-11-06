# Agent Note: F0 risk prototypes in a disposable prototype tree

Status: implemented

English | [简体中文](2026-10-31-f0-risk-prototypes.zh-CN.md)

## Problem

Fons began with a design baseline. F0 needs small executable experiments for PG ownership, real Go/WASI, independently built React plugins and native Windows arm64. A prototype result must not be confused with a framework, SDK freeze or platform-support statement.

## Decision

Keep all disposable implementation under `prototypes/f0`, outside the product directory skeleton. Go experiments share a locked module; Web plugins are independently built projects with a locked workspace. Native Windows arm64 remains a separate prerequisite.

The first implementation's results are historical in Git at `02f6259`. Its self-invented WASI envelope had already been replaced there. Subsequent acceptance repairs are recorded in [the F0 repair note](2026-11-02-f0-acceptance-repairs.md) and the [execution guide](../../../f0-prototypes.md). The old top-level evidence JSON must not be cited as a new run.

New execution uses explicit case statuses, original reports, command logs, source/specification/lock identities and artifact digests. Available Linux checks and native Windows qualification have separate outcomes. A passing Linux gate cannot promote a blocked native case.

## Alternatives considered

Putting disposable experiments in `core`, `storage` or a public SDK would make unimplemented product boundaries look delivered. Requiring the entire framework before risk experiments would postpone the questions F0 must answer. Isolated helper processes, controlled queries and a small HTTP fixture provide the needed observations.

Emulation and cross-compilation are useful checks but do not answer the native Windows arm64 question, so they cannot close it.

## Consequences

The shared prototype layout remains useful while implementation is not frozen. The [candidate record](../../../../prototypes/f0/candidates.json) distinguishes selected versions/minimum OS from validated support. The core/SDK license and complete dependency inventory still require O02 closure.

The earlier compiler/version mismatch is not carried forward as current proof: new measurements use the official Go 1.26.0 archive after digest verification. New report metadata identifies the actual compiler rather than inferring it from `go.mod`.

F0 remains open where native execution, publication-durability validation, minimum-version qualification or licensing inputs are absent. Results from one PG/browser/OS combination are not full F3 qualification.

## Verification

Use the current run identified by `prototypes/f0/evidence/index.json`, preserving its complete artifact directory. The repair note records actual checks. No archived notes or archive manifests were modified.
