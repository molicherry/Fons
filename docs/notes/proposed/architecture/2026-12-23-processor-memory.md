# Agent Note: Bounded linear memory for fresh processor instances

Status: proposed

English | [简体中文](2026-12-23-processor-memory.zh-CN.md)

## Problem

[Native Windows run 51357309562](https://github.com/molicherry/Fons/actions/runs/51357309562) measured a three-processor p95 of 244.74 ms under the original 250 ms gate. Each command constructs three independent WASI instances. Linear memory allocation and growth can induce garbage collection in the request path. AR10 and A06 require precise upper bounds and isolation.

## Proposal

Reserve up to 4 MiB of backing capacity for each new guest that initially needs 2 to 4 MiB. Expose only the declared length. Grow on demand within the module maximum and the 512-page Host ceiling. Each invocation owns an isolated, initially zero-filled memory and a new instance. The allocator exists only in the tagged Host.

[Windows run 51359689376](https://github.com/molicherry/Fons/actions/runs/51359689376) passed 412 tests and subtests, legacy recovery and receipt replay. Three-stage p95 was 262.64 ms with fresh reservations and failed the unchanged budget. On two CPUs, a bounded store of four cleared buffers reduced the median p95 but still had budget misses. The first revision discarded all guest storage on return.

A two-CPU profile of real commands attributes about one third of CPU samples to applying data segments. The example Go toolchain splits zero runs into thousands of separate active initializers. Coalesce the segments only in the transient compilation input after the original module passes validation and compatibility checks. Require internal non-shared memory, constant in-bounds offsets and no data-count section, passive segments or data index operations. Preserve the exact original file, pins and instructions, apply writes in order and bound the temporary image. Measure the earlier Host as a separate diagnostic after the current release passes its own original budget.

[The longer Windows comparison](https://github.com/molicherry/Fons/actions/runs/51368335850/attempts/2) changed that tradeoff. Peak working set reached 328,752 KiB, above 262,144 KiB, over 1,980 complete three-stage calls including warmup. Permit bounded reuse after coalescing, with at most four 4 MiB arrays in each optional Host. Only a completed call may return a cleared array. A runtime free, guest exit or cancellation alone cannot start reuse. Never retain a guest instance, a grown allocation, a query session or a permission. Drop cached storage on last program retirement. Choose bounded strong references so concurrent requests can reuse all four blocks across collections.

A Linux heap trace shows that the high-water mark can occur during preparation. The validation interpreter produces short-lived code for the original module. When this validation path handles at least 1 MiB of input, trigger one collection after closing the interpreter, before compiling the transient image. Keep both validation passes, the process-wide GC configuration and the request path unchanged. Report process peak RSS after each cold setup and measured combination. Keep the whole-process gate, including setup, unchanged.

## Alternatives considered

Keeping live instance pools would share mutable state. Preallocating maximum memory for every provider reserves resources even for idle providers. [Six orders of three experimental builds](../../../evidence/f2a/processor-memory-20261223.json) put median p95 at 140.00 ms with the original allocator, 112.57 ms with four cleared buffers and 101.48 ms with fresh reserved capacity. The pool used less peak memory but kept idle capacity and added a cross-call cleanup obligation.

[Twelve two-CPU trials](../../../evidence/f2a/processor-storage-20261223.json) compared new allocations, strong references and weak references with and without an early collection. Among the two runs per variant, the original process peaks were 187,556 and 196,160 KiB. Strong references alone peaked at 202,576 and 188,296 KiB. With early collection they peaked at 130,896 and 129,160 KiB. Weak references with the same collection had similar memory usage but a wider range of worst p95 values, 169.38 to 223.96 ms versus 194.58 to 204.73 ms. A second optimizing compilation also reduced peak memory in a local probe but nearly doubled preparation time.

## Acceptance criteria

Require evidence of a benefit on the measured workloads, zero contents across calls and growth, fixed idle capacity, a race pass and native compatibility on both amd64 targets. Keep the default build independent of the allocator.

## Risks

The allocator hook is experimental in the pinned wazero version. Growth can temporarily hold the previous allocation during copying. Changes in runtime cleanup or allocation semantics require a new review. An explicit collection can affect other work in the same process during setup. Released programs leave no reusable storage on an idle Host. A Host with prepared programs can retain up to 16 MiB between calls.
