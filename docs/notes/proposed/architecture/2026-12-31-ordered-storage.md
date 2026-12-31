# Agent Note: Limit synchronous work on a busy ordered record stream

Status: proposed

English | [简体中文](2026-12-31-ordered-storage.zh-CN.md)

## Problem

The merged amd64 checkout at `40d5627` missed the one-second active-cycle p95 on the development volume. Independent file writes also stalled there. The [paired Linux run](https://github.com/molicherry/Fons/actions/runs/52652536036) passed both 900-cycle checks on another disk. [Prior measurements](../../../f3-attached.md#external-clock) saw both stream contention and WAL waits. A device pause can delay the writer holding the stream and every queued publisher.

## Proposal

Separate storage qualification from application timing. Count actual business commits, effects and waiters on disposable PostgreSQL stores. Compare a shorter receipt path and bounded sharing of synchronous work by already waiting built-in replacements. Preserve the [publisher budget](../../implemented/architecture/2026-12-24-publisher-admission.md), source fencing, per-operation authorization, revision checks, receipt replay, contiguous event sequences and post-commit confirmation. Keep unrelated modules, the default executable and public SDK out of the change. Retain a variant only with measured benefit.

At the Host boundary, complement the adapter's real lost-reply test with two controlled outcomes for one shared transaction. Stage all members in PostgreSQL. Roll the group back or confirm the commit, then report an ambiguous outcome to the Host and cancel one caller. Check the write barrier, reopen without the fixture and reconcile each original operation ID. Replay both pending and confirmed IDs and drain events once. Keep the fault injection in tests.

The [second runner](https://github.com/molicherry/Fons/actions/runs/52924575880) exposed a regression. When the disk probe's p99 sync took 0.374 ms, all 24 pairs with SQLite control lost throughput at 32 callers. Serial work behind the stream lock and a savepoint per member can cost more than sharing a fast COMMIT saves. Compare individual commits, unconditional sharing and a bounded history of actual COMMIT times on the same store. Prefer individual commits with no evidence of pressure. Keep the option to drain an already full publisher queue in groups. Do not delay a caller to collect samples. Test the decision at the boundary, after a slow period, across stores and on partial failure.

The [Windows clock investigation](../../implemented/testing/2026-12-24-f3-native.md) found that a Go 1.26.0 system interrupt tick could span a complete request. Measure the PostgreSQL scheduling hint with QueryPerformanceCounter on Windows. Compare ticks to the threshold without rounding. A bad counter reading must not influence the next scheduling decision or the outcome of a write. Leave transaction deadlines on the Go runtime clock.

The Windows clock first used `golang.org/x/sys/windows`. The dependency check rejected the recovery, service-data and service-full profiles. The package sets were equal but their traversal order changed. Use the standard library's exact `kernel32.dll` name registered by Go 1.26.0 in `syscall/zsyscall_windows.go`. Keep the approved lists and digests intact.

A [third independent runner](https://github.com/molicherry/Fons/actions/runs/52941345432) also saw lower throughput at 32 clients with fixed groups and fast synchronization. Observe PostgreSQL WAL writes and sync calls around each comparison process on a separate isolated cluster. Keep both snapshots outside the timed client process. Verify server lifetime, reset time, counter order, original durability settings and association with each interval. Include calibration in validation and exclude it only from summaries. Treat cluster-wide counters as diagnostics because they include setup, background activity and teardown.

In [the original HTTP clock experiment](../../../f3-attached.md#external-clock) each linked command had its own PostgreSQL COMMIT. A group has one physical result covering several commands. The earlier overlay no longer finds the PostgreSQL query or the active publisher wait. Preserve the original loads, ranks, effects, budgets and external clock. Measure each wait up to selection. Associate shared stages with the correct logical calls but count a confirmed record COMMIT only once by width. Reconcile the weighted total with requests including warm-up. Compare against `40d5627` on Linux. Pin the separate historical publication-only change to its own revision. Keep all hooks in temporary test builds.

Several slow local processes ended with high virtual CPU steal. An end window can include cleanup. Have the same external observer sample system CPU counters every 100 ms. Retain total and stolen ticks per interval and check overlaps on the aligned clock without attributing causality to any one request.

The local `40d5627` completed 21,424 calls but acknowledged only 15,231 deliveries by the 120-second drain limit. The diagnostic originally saved stage timings only after a complete drain. Preserve the measured timings and counts on timeout and keep the result incomplete. Run the full timing comparison in both orders on demand on the existing Linux runner. Bind the test volume to its whole device and validate a separate file inventory and report schema. Keep the original acceptance commands and budgets.

With the candidate and the original 12,016-write load, the instrumented local process confirmed 11,220 deliveries by the same limit. Keep that failed measurement. On a PostgreSQL primary compare locking the existing offset and inserting a contiguous receipt in one statement. The transaction must still hold the row lock while the owner's effect runs, expose the old watermark to that effect and roll back together on any failure. Verify both unique keys, replay, retention and concurrent creation.

Separately compare one shared admission per built-in delivery and its ACK or retry. Do not admit an entire turn at once. Preserve each transaction's separate budget, ownership check after waiting, fence, commit and recovery. Bound the pair by the existing shared deadline. Check exclusion of control operations, failure to ACK after an uncertain target commit and recovery after a lost source reply. Measure balanced trials with a real attached source and count physical transactions and effects.

The [offline review](https://github.com/molicherry/Fons/actions/runs/53005354658) on the new timing inventory failed because importing the native checker also required `jsonschema`. Reproduce with Python site packages disabled. Load the native checker only for F2/F3 reports. Keep duplicate-field rejection, byte limits, full native schema verification and the original offline dependencies.

Alphabetic JSON field order puts the initial seed last. That produced a local CPU steal estimate of 29.5% during the drain instead of the chronological 25.4%. Use the driver’s execution order, sum whole CPU intervals per phase and reject publisher waits or record COMMITs outside their phase.

Combining just the PostgreSQL queries improved both rate and the p99 of 16 deliveries in two interleaved trials. Sharing admission did not consistently improve the tail and could delay control operations. Retain separate admission per transaction. Reuse the A10 process cuts before COMMIT and after a lost reply on an established stream. Also check the row lock during the effect, owner rollback and competing retries.

On reconnection, the optional Redis cache issues the five existing read-only checks on the same connection in one pipeline. The server, memory policy, persistence mode, memory limit and absence of the facts key must all pass. Only then may a projection command run. [Post-commit refresh](../../implemented/architecture/2026-12-24-projection-refresh.md) retains its 25 ms context deadline. A direct cache read after the outage establishes availability before one replay. It cannot modify or refill a projection. The pause test still requires the paused response within 150 ms, an unchanged receipt, one effect and an actual updated cache hit.

On the development volume `3906e21` exceeded the one-second A12 limit with eight clients. A separate half-hour file probe reproduced two consecutive eight-sync bursts of 2.106 and 1.722 seconds. Test whether one confirmed record COMMIT taking at least 100 ms, the existing long-wait observation threshold, warrants an immediate response. In disposable PostgreSQL fixtures compare the original Host, the current four-member limit, an immediate four-member response and a six-member response that can clear the remainder of an eight-call burst behind two publishers. Inject a delay just once per physical transaction through a deferred constraint trigger. Keep real synchronous commits enabled. Count top-level transactions, check every receipt, replay, event and effect, and include fast, moderate and sustained delays. The injected waits model additional serialization. They cannot reproduce a particular device or guarantee a response deadline.

Only retain a change if it reduces serialized work and the long tail without expanding ordinary groups, waiting to collect members, adding publication slots, weakening cancellation, or changing single-record or SQLite semantics. Require a separate uncertainty and recovery check at every admitted maximum width. Keep the rejected host and disk observations irrespective of later passes.

## Alternatives considered

One sample per member would overcount physical COMMITs. Charging only the leader would omit the same wait on a follower at p99. Whole-process WAL counters include other transactions.

Increasing queue depth would hide a bottleneck until more calls accumulate. Switching off WAL synchronization would lose the tested recovery boundary. Measuring only a faster disk would miss stalls that can occur on an actual deployment. A per-volume preflight can expose deployment risk even if a software change helps under contention.

## Acceptance criteria

Use the same Linux amd64 F2 HTTP driver, same durable services, both control stores and the same workload on both sides of a balanced comparison with `40d5627`. Keep all 1, 8 and 32 client groups. Report paired rates, p99, rate variation and any incomplete processes. Separately observe 8-write bursts with file synchronization and the native F3 cycles. Do not mix results from different disks. Exercise AR03–AR07 and AR10 with real PostgreSQL, including interrupted commits, cancellation, queue overflow, revision conflicts, replay, event drain and recovery. Recheck the default binary, Windows amd64 and release boundaries. ARM64 stays deferred.

The first [A09-05](../../../acceptance-spec.md) failure returned a stale display after a confirmed SQLite update. A timed copy reproduced four missed refreshes in 24 trials. All four replay updates took more than 25 ms. In two series of 1,024 fresh connection pairs, p99 for the five checks fell from 14.99 to 5.02 ms and from 12.73 to 5.56 ms. Maximum time through the first command increased in both series. The revised test passed 40 times with race detection. Connection checks reject a wrong configuration, denied commands and a facts endpoint. No deadline, wire format, TTL or fact transaction changed.

In a broader test the first direct read reported an unavailable dependency after resumption. Only on unavailability or a deadline, the test now records the error and makes one more direct read. Each probe retains its 75 ms limit. Three repeats passed 63 cases and subcases, including one observed first-probe failure followed by successful reconnection. The Host adds no retries.

Each of the 224 processes ran eight timed commands and checked nine effects and 16 replays. With a 250 ms delay per transaction the median slowest request across eight bursts was 1,140 ms at the previous limit and 863 ms with an immediate six-member limit. Eight and one bursts respectively exceeded a second. At 180 ms the medians were 838 and 641 ms. With no delay and with a 20 ms delay, the new medians were higher. Neither case justifies expanding ordinary groups. With the two recorded long delay sequences, the six-member limit still exceeded one second in 12 of 16 bursts. Use that limit only while the most recent valid COMMIT sample on this store is at least 100 ms. Keep the original admission and transaction budgets. Require both limits in the recovery checks and bind timing evidence to the measured source revision.

Five race-enabled rounds with `fons_data` and three with `fons_web,fons_data` passed 192 cases and subcases. Sixteen stalled publisher trials drained 34 commands in 10–12 physical commits. Nine trials reached width six. For both group limits a separate recovery test interrupted confirmation after a commit and after a rollback, disconnected one caller and reconciled all 33 original operation IDs on restart. The updated verifier accepted the Linux and Windows preview reports and rejected 69 altered reports.

## Risks

Sharing a transaction can introduce a new wait cycle, couple failed calls or outlive a grant. Any design must bound these effects and preserve operation identity on uncertain commits. No optimization can bound time spent waiting on a nonresponsive storage device.
