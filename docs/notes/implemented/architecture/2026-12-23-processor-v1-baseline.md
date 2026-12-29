# Agent Note: A versioned processor/v1 compatibility baseline

Status: implemented

English | [简体中文](2026-12-23-processor-v1-baseline.zh-CN.md)

## Problem

The [processor design](../../../detailed-design/plugins.md) and envelope schema describe directions and capabilities. Host validation, concrete imports, error paths, owner payload constraints and reproducible cross-language checks still need a common compatibility boundary under AR03, AR06, AR10–AR12 and A06.

## Decision

Pin the processor/v1 wire profile for the currently exercised amd64 scope, with exact protocol and WASI imports, transport codes, JSON policy, limits and golden vectors. Check the production runtime against independent guest and schema fixtures, including cold instantiation, invalid envelopes and memory-limit behavior. Separate this boundary from the SDK, owner schemas, installers, distribution and deferred platforms.

The ordinary Windows clock reported zero elapsed microseconds for a fresh instance on two native runs. Use the Windows performance counter for the two isolated timings in the test binary. Reject unmeasurable samples. Keep the end-to-end client clocks and production Host unchanged.

[Wasm invocation cost](../../../design.md#102-wasm-invocation-cost) also requires separate validation, transformation and CPU workloads. Measure one and three stages of the same Go rules both natively and through the production Wasm call path, using 64 and 4,096 bytes at 1, 4 and 8 workers. Each cell has 10 warmups and 100 timed calls. Apply the original F1 numeric gates to each cell and process peak memory, independently of the end-to-end Host checks. Use fresh processes per variant, one compiled program per Wasm stage, a fresh instance per stage per call and no race instrumentation for the cost comparison. Keep the fixture, timing code and resource probe out of shipped executables.

## Alternatives considered

A schema digest alone misses memory and query semantics. Freezing every implementation detail couples the protocol to one compiler. An unversioned allowlist can silently expand capabilities.

## Verification

[Native verification](../../../f2a-acceptance.md) used Go 1.26.0 and wazero v1.12.0 on Linux and Windows Server 2022 amd64. The [independent command](../../../../examples/processors/compat/main.go) invokes all four query functions, round-trips UTF-8, int64 and base64, and rejects excess bytes. Both platforms agree on guest and initial memory digests. The schema checks accept 18 valid documents and reject 15 negative vectors. Runtime cases include the six transport errors, cancellation, isolation, strict envelope handling, exact imports and resource bounds.

All 72 direct cost combinations per platform and all three sets of end-to-end checks passed the stated thresholds. The frozen [machine profile](../../../contracts/processor-v1.abi.json) has SHA-256 `7ad2b0be8e92a8bf98895289918fe09851ecb22378817ffd36701f34322a9567`. [Wire compatibility](../../../processor-v1.md) is scoped to these two amd64 targets. Public SDK and four-target qualification remain open.

## Consequences

Strict validation can reject previously accepted malformed programs. Future incompatible changes need a new ABI identifier. Guest source and profile pins guard accidental drift. They do not authenticate a publisher.
