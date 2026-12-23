# Agent Note: Bounded linear memory for fresh processor instances

Status: proposed

English | [简体中文](2026-12-23-processor-memory.zh-CN.md)

## Problem

[Native Windows run 51357309562](https://github.com/molicherry/Fons/actions/runs/51357309562) measured a three-processor p95 of 244.74 ms under the original 250 ms gate. Each command constructs three independent WASI instances. Linear memory allocation and growth can induce garbage collection in the request path. AR10 and A06 require precise upper bounds and isolation.

## Proposal

Reserve up to 4 MiB of backing capacity for each new guest that initially needs 2 to 4 MiB. Expose only the declared length. Grow on demand within the module maximum and the 512-page Host ceiling. Each invocation owns fresh memory and a new instance. The allocator exists only in the tagged Host.

## Alternatives considered

Keeping live instance pools would share mutable state. Preallocating maximum memory for every provider reserves resources even for idle providers. [Six orders of three experimental builds](../../../evidence/f2a/processor-memory-20261223.json) put median p95 at 140.00 ms with the original allocator, 112.57 ms with four cleared buffers and 101.48 ms with fresh reserved capacity. The pool used less peak memory but kept idle capacity and added a cross-call cleanup obligation.

## Acceptance criteria

Require evidence of a benefit on the measured workloads, zero contents across calls and growth, fixed idle capacity, a race pass and native compatibility on both amd64 targets. Keep the default build independent of the allocator.

## Risks

The allocator hook is experimental in the pinned wazero version. Growth can temporarily hold the previous allocation during copying. Changes in runtime cleanup or allocation semantics require a new review.
