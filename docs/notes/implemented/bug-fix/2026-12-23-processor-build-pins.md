# Agent Note: Reproduce local processor pins outside Git

Status: implemented

English | [简体中文](2026-12-23-processor-build-pins.zh-CN.md)

## Problem

Go includes the repository revision, time and dirty bit in local Wasm builds by default. Committing an unrelated file changed an otherwise identical example's release pin. This complicates A07 traceability and comparison with exported sources.

## Decision

Use `-trimpath -buildvcs=false` for the example build and WASI test builds. Compare the three benchmark bundles with fresh builds from exported project files. Keep the release digest over unmodified integrity bytes.

## Alternatives considered

Trusting filenames or stripping the digest calculation of build metadata would weaken the binding between approved bytes and installed code. Documenting Git state alone does not cover exported sources.

## Verification

The [repeated optional run](../../../evidence/f2a/pinned-linux-amd64-20261223.json) matched all three pins between the checkout and exported sources. The default and optional Host digests matched the [earlier run](../../../evidence/f2a/linux-amd64-20261223.json). All 360 tests/subtests, 19 Host scenarios and three budget rows passed.

## Consequences

A deterministic local digest is not evidence of an approved publisher. Keep source revision evidence outside the guest. Existing content IDs retain their original meaning.
