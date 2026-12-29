# Agent Note: Make production release prerequisites verifiable offline

Status: proposed

English | [简体中文](2026-12-29-production-release-controls.zh-CN.md)

## Problem

The [private release](../../../f4-release.md) rehearses recovery but grants no production distribution rights. A presence flag or a preview signature cannot establish an approved origin or a safe transition.

## Proposal

Bind release policy to reviewed SDK, platform and dependency evidence. Specify responsibilities for immutable promotion, independent authorization, key lifecycle, installation, rollback and incident response. Exercise isolated release controls with test keys and keep real public promotion closed.

## Alternatives considered

Publishing a test-signed candidate or relying on an editable approved flag would bypass AR09 and AR12. A network publisher would add unnecessary credentials and dependencies.

## Acceptance criteria

Validate measured inputs and report specific blockers. Exercise positive and negative origin, freshness, replay, scope, rollback and revocation cases. Refuse missing evidence, unresolved licensing or unauthorized promotion before side effects. Refer to A07, A11 and A12 for retained data and recovery boundaries.

## Risks

Operators must supply independent time, trust and release state. Test keys never confer authority over production. Physical recovery and ARM64 remain open.
