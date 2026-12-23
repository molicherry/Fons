# Agent Note: Separate processor CPU time from the native response interval

Status: implemented

English | [简体中文](2026-12-23-processor-wait-evidence.zh-CN.md)

## Problem

The same optional amd64 executable produced three passing Windows samples each in runs 51411668938 and 51413420488. Pipeline p95 reached 358.76 ms in run 51410645389 and 728.00 ms in run 51417161837. Both missed the 250 ms limit. Pipe phases show a long response interval but cannot explain it.

## Decision

Measure cumulative Host user and kernel CPU, process I/O and system busy and idle CPU immediately outside the measured request set. Preserve the original monotonic clock for request latencies and throughput. Retain a compact completion timeline to tell a brief stall from a uniformly slow row. Keep per-run verdicts and the first failed row even if verification stops early.

## Alternatives considered

Rebuilding a guest for a lighter workload would lose comparability. Retrying or averaging over failed requests could hide a tail regression. Continuous tracing inside the Host changes the measured binary.

## Verification

Each of the three [candidate sets](../../../f2-acceptance.md) at `9b9991a` met the original limits. The Windows reports retain counters and every twentieth completion. In run 51418926925 the same executable failed at 373.07 ms and passed on a fresh runner. Busy time outside the Host was higher in the failed sample. In the additional control at 24a0bd4 even the unchanged default Host reached 576.41 ms. See the [full attempt history](../../../evidence/f2/amd64-20261223/index.json) for earlier misses and separate comparisons.

## Consequences

System time includes all processes on the VM. Processor counters alone cannot identify an I/O stall or a scheduling cause. Shared Windows runner tails remain a release risk.
