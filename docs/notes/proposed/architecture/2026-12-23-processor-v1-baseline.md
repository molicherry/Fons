# Agent Note: A versioned processor/v1 compatibility baseline

Status: proposed

English | [简体中文](2026-12-23-processor-v1-baseline.zh-CN.md)

## Problem

The [processor design](../../../detailed-design/plugins.md) and envelope schema describe directions and capabilities. Host validation, concrete imports, error paths, owner payload constraints and reproducible cross-language checks still need a common compatibility boundary under AR03, AR06, AR10–AR12 and A06.

## Proposal

Pin the processor/v1 wire profile for the currently exercised amd64 scope, with exact protocol and WASI imports, transport codes, JSON policy, limits and golden vectors. Check the production runtime against independent guest and schema fixtures, including cold instantiation, invalid envelopes and memory-limit behavior. Separate this boundary from the SDK, owner schemas, installers, distribution and deferred platforms.

The ordinary Windows clock reported zero elapsed microseconds for a fresh instance on two native runs. Use the Windows performance counter for the two isolated timings in the test binary. Reject unmeasurable samples. Keep the end-to-end client clocks and production Host unchanged.

[Wasm invocation cost](../../../design.md#102-wasm-invocation-cost) also requires separate validation, transformation and CPU workloads. Measure one and three stages of the same Go rules both natively and through the production Wasm call path, using 64 and 4,096 bytes at 1, 4 and 8 workers. Each cell has 10 warmups and 100 timed calls. Apply the original F1 numeric gates to each cell and process peak memory, independently of the end-to-end Host checks. Use fresh processes per variant, one compiled program per Wasm stage, a fresh instance per stage per call and no race instrumentation for the cost comparison. Keep the fixture, timing code and resource probe out of shipped executables.

## Alternatives considered

A schema digest alone misses memory and query semantics. Freezing every implementation detail couples the protocol to one compiler. An unversioned allowlist can silently expand capabilities.

## Acceptance criteria

Run real standalone Go/WASI commands, all four imports, int64 and base64 round trips, cancellation, strict negative vectors, resource boundaries and the original F1 workload. Require independent native Linux and Windows amd64 evidence for the current product scope. Keep the broader four-platform freeze open.

## Risks

Strict validation can reject previously accepted malformed programs. Future incompatible changes need a new ABI identifier. Guest source and profile pins guard accidental drift. They do not authenticate a publisher.
