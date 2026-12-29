# Agent Note: Make production release prerequisites verifiable offline

Status: implemented

English | [简体中文](2026-12-29-production-release-controls.zh-CN.md)

## Problem

The [private release](../../../f4-release.md) rehearses recovery but grants no production distribution rights. A presence flag or a preview signature cannot establish an approved origin or a safe transition.

## Decision

Bind release policy to reviewed SDK, platform and dependency evidence. Specify responsibilities for immutable promotion, independent authorization, key lifecycle, installation, rollback and incident response. Exercise isolated release controls with test keys and keep real public promotion closed.

## Alternatives considered

Publishing a test-signed candidate or relying on an editable approved flag would bypass AR09 and AR12. A network publisher would add unnecessary credentials and dependencies.

## Verification

The [production procedure](../../../f4-production.md) and [offline check](../../../../tests/qualification/review.py) use independent release and qualification indexes. The reconstructed private manifest remained `78fe894abf52415492fef8fd230a2d1452328bde906291f7c943fa2e1acca006`. The two original CI archives matched the stored observations. Ten review tests and six earlier package tests passed. Output inside the measured directories could have invalidated their exact inventories. The command now rejects such destinations including directory aliases and existing files.

Two disposable signing roles selected, withdrew and restored the same measured subject in the [exercise](../../../../tests/qualification/drill.py). Fifteen intentional refusals passed. The public check refused all seven open conditions without writing a release file. An independent clean checkout repeated the guide and generated an identical full report. A [branch check](https://github.com/molicherry/Fons/actions/runs/52444096034) verified the stored evidence and refusal behavior. No online state, official signature or production publishing action is implemented by this exercise.

## Consequences

Keep the original five private files together and verify them before any exercise. On [`6fd998b`](https://github.com/molicherry/Fons/commit/6fd998b30a4d495f1b4cffcca32d56f68239c8b8) an independent offline rebuild reproduced all five files and the complete qualification report byte for byte. [The offline CI check](https://github.com/molicherry/Fons/actions/runs/52447392407) also passed.

Operators must supply independent time, trust and release state. Test keys never confer authority over production. Physical recovery and ARM64 remain open.
