# Agent Note: Assess F3 from an independent application

Status: implemented

English | [简体中文](2026-12-26-external-application.zh-CN.md)

## Problem

The [acceptance cases](../../../acceptance-spec.md) exercise Host behavior, storage and separately built plugins. The [headless module](../../../../examples/headless/module.go) imports private packages. A project outside `fons.dev/fons` cannot use it to demonstrate application assembly. A working CLI, browser or WASI guest proves a different interface.

## Decision

Use E01–E08 to track evidence for one separately versioned application. Keep the A01–A12 tests, fault controls, limits and verdicts. Link each applicable result to the exact application, contract, version, build and workload. Add a check only for an observable difference the current driver cannot demonstrate. During F3, validate the smallest usable assembly contract before freezing or distributing the SDK in F4. Preserve the small default build.

Require E01, E02, E03, E05, E07 and E08. Require E04 and E06 for the respective capabilities declared before the run. Record missing prerequisites as `blocked` and unexecuted available cases as `not-run`. A client, a module and a whole application have separate identities. Check the caller’s imports, the lock and the executable it actually runs. Reuse a prior observation only when the inputs and assertion match.

Build and test a separate module in a clean directory with its own dependency lock, `GOWORK=off` and only public imports including tests. Keep [the E mapping](../../../acceptance-spec.md#external) and cite applicable A evidence. Exercise all six application and SDK builds, plugin compatibility, owner data, transaction and batch behavior, explicit overload, external identity and revocation, isolated Hosts and client parity. Measure the default program and the consumer separately against predeclared limits. Check actual SQLite data and receipts independently. Preserve the F1 binary and the Web SDK and processor ABI locks. Use Linux amd64 first and keep Windows native results separate. ARM64 stays deferred.

Use `example.net/notebook` with its own go.mod and go.sum. Its public command and target projection use the existing editor’s wire contract. It owns a revision journal, a second owner's table, append-only schema history and explicit trimming of old versions. Run three application revisions, two SDK previews, compatible and incompatible UI artifacts, and a saved copy at each step. An offline slot, a deployment principal, the command pair and an explicit retry window are in scope. No asynchronous business events, third-party processor loading, additional sources, mobile clients or distributed identity are advertised by this consumer. Cite A06, A07, A09 and A10 for the separate implementations. Use the JSON-lines client outside HTTP, the embedded API and an opt-in Web build using the real loopback React shell. Keep E04 and E06 applicable.

Pin the first notebook and SDK to `4eb3179`. Advance the application revision and append an owner migration with a searchable index. Use a real application-built offline module proxy with exact Go module sums, an external module path, no replace directive during acceptance and a final build with network resolution disabled. The second SDK accepts clients requiring the first protocol. The first refuses clients requiring the second. Reject wrong binary pins, a changed binding or command contract, a missing retry window, migration drift and direct downgrades. Keep the original offline pair throughout upgrade and rollback.

Select one editor slot by an explicit API pairing, runtime and independent plugin pin. Reuse the [React manager](../../../../internal/plugin/react/manager.go), the [loopback server](../../../../internal/modules/webapi/server.go) and the [A08 plugin fixture](../../../../web/acceptance.mjs) under `fons_web`. The application owns the HTTP transport and an authenticated JSON-lines client. Register sessions only from the trusted local composition root. Hold the same Host lifecycle through requests, use the same command, owner and application policy across transports, check Web sessions again at commit and notify after confirmed changes. Prove cross-client reads, replay and denial, a compatible editor upgrade and refusal of an incompatible editor before the selection changes.

## Alternatives considered

Repeating the full fault suite for every example would make an independent run easier to find. It would also duplicate fixtures and let thresholds diverge. Giving a repository example access to private packages reduces setup but conceals missing public interfaces.

## Consequences

Test different slots in separate processes and also two embedded Hosts in the same process. Preserve exclusive ownership of each slot. Application adapters choose their own transport and identity provider. Require checks for every capability they declare.

The [preview](../../../go-preview.md) lets a trusted Go application register an owner without importing private packages. The preview does not sandbox Go modules. Its executable pin requires offline handoff and a preserved rollback copy. The local proxy verifies an external module build. Public module distribution and API stability remain F4 work.

## Independent consumer and budgets

E02 uses FULL SQLite with a 3 s call deadline and 32 concurrent calls per Host. Run closed-loop, without pacing or silent retries. Use 3 rounds of 192 calls for each of single writes at 1 client, atomic groups of 8 at 8 clients, 1 write per 4 mixed calls at 8 clients, and synchronized bursts of 32 writers. Use distinct keys and 1,024-byte text, time the call through result, include operation allocation outside its latency in wall time and count failed attempts separately. Require at least 30 completed calls/s, p99 below 2 s per round, no unexpected failures and complete drain. Publish quantiles, batch rates and population CV without promising a general service level. Separately occupy all 32 slots and require immediate explicit overload and recovery. Prove an error after the first write rolls back the whole batch, with no receipt, then confirm same-ID retry, replay and final rows.

For E07 keep the existing default binary and dependency budget, plus an exact Linux amd64 hash comparison with `a828c09` in the same toolchain. Compare the independent stripped headless build with its Web-capable build without Web configured, at GOMAXPROCS=4. Cap sizes at 12/18 MiB respectively. Require no listener or extra pool, no background application workers or plugin files, at most 24 open descriptors, 32 threads, 14 goroutines, 40 MiB RSS and 150 ms CPU per 5 s idle observation. Require no physical writes during idle. Use 3 alternating pairs after startup and account for platform-specific inventory separately. No ARM64 attempt.

## Schema and selection cut

A11 already covers interruptions inside migrations. For each upgrade on a disposable copy of the independent application add an aborting SQLite trigger on the second release selection only. Run the normal upgrader and verify the new schema is durable but neither selection nor configuration advanced. Remove the trigger, check that the old binary refuses the partially upgraded copy and resume the same pinned upgrade. Keep an untouched original for rollback.

## Editor selection and peer sessions

The preview pairs exactly one plugin and one slot. A replacement activation would otherwise insert a missing binding or increment a stale one. Before restoring or changing the selected editor, verify the persisted activation, provider, slot, contract and positive matching revision in the same snapshot. Refuse a stale expected revision even for an already selected release. Check the installed manifest before admitting requests. Cover missing and changed binding revisions on disposable offline copies. While two Web processes are live try each grant at the other listener, close the second and keep using the first. Keep the A08 protocol tests unchanged.

## Windows coverage

Let the existing Windows Server 2022 job exercise the same SDK and application tests through the standard F3 command, using the developer dependency and the Web build tag. Require the four embedded application tests and the registration, startup, commit and cleanup checks. Use the same test-event parser as F2. Record this as native smoke coverage only. The offline proxy, version matrix, Linux process counters and browser handoff remain separate evidence. Cross-compilation or a queued CI job cannot substitute for execution.

## Reviewing this evidence

Run the existing [F3 reviewer](../../../../scripts/review-f3.py) against the measured source inventory. Reuse the platform, recovery, processor, browser and negative checks unchanged. For the added consumer, join the same-commit native reports and Web pins to its own report, check the executable’s SDK checksum and dependency graph and recompute summaries from individual timings. Reject altered evidence in memory. Pin the previous investigation by its inventory digest. Earlier diagnostics retain their own build, failures and scope. Include the current paired write series and interrupted trials separately. A partial platform index cannot certify both amd64 targets.

## Verification

The [independent application](../../../f3-application.md#external-app) at `386a352` passed E01–E08 on Linux amd64, including both conditional requirements. All six pairings built against the pinned module exports. The two incompatible combinations refused startup before creating a slot. Six upgrade refusals kept the selection intact. Both valid transitions resumed with the correct checksums after the selection failure. Both saved copies reopened with the corresponding program. All four original receipts matched even after pruning. Three runs of each embedded test passed under the race detector. The [case index](../../../evidence/f3/amd64-application-20261226/diagnostics/consumer-reuse.json) joins 32 distinct A cases to the existing results. Windows ran the smaller assembly and consumer smoke suite. ARM64 remains deferred.

## Readiness and idle workers

In the first `d65f856` run each idle budget passed, then the assertion of equal worker or database handle counts across all six processes failed. Its report is incomplete. In a separate 80-start repeat using the same builds, all processes had four database handles. At readiness one headless process reported two goroutines and 79 processes reported three. Check the user goroutine stacks at readiness and after idling in a disposable diagnostic build. Do not save paths, arguments or stack data.

Keep the original budgets including the readiness limit and the two profiles' identical database handle counts. In the consumer only, on explicit request record the worker count at input EOF after the full idle window and before closing the Host. This keeps the window free of requests. Check the same settled count across all six processes and reject any additional persistent worker beyond the main loop and the SQL pool. Retain both counts in the independent evidence and include the original failure.

In six traced launches, transient workers originated in `database/sql.(*Rows).initContextClose` and `modernc.org/sqlite.interruptOnDone`. All six reached EOF with just the main loop and one `database/sql.OpenDB` worker. This explains why a single startup snapshot is unsuitable to detect retained workers. The original run did not record the individual idle rows before rejection, so the exact startup value of each original process remains unknown. The six final five-second windows all had two remaining goroutines.

## Rechecking E02 variation

In `6d00409` each independent round passed. Eight concurrent batch clients had p99 values of 28.34, 24.16 and 159.22 ms. Preserve the original run. Repeat [the same application test](../../../../examples/notebook/load_test.go) with three valid application and SDK pairs (`11`, `12`, `22`). Keep the Go proxy exports, source locks, FULL durability, GOMAXPROCS, input and original budgets. Each run gets a fresh directory and process. Use one calibration per pair and then two cycles of all six permutations, reversing the second cycle. Use the same [post-shutdown join](../../../../tests/f3/notebook_checks.py) after each run. The other independent fixtures need to be set up only once per pair. Compare pooled tail and both pooled and median within-process rate variation. Report slow runs separately. This is a diagnostic for short batches. Never replace the native report, remove outliers or claim a general service level from it.

## Locating the E02 burst tail

In the `63a764f` notebook the second 32-client burst round had 15 calls of at least 100 ms, p99 of 155.52 ms and 568.48 calls/s. The other two rounds recorded 1,056.46 and 925.71 calls/s. A sorted latency vector cannot tell whether these slow calls waited behind the same transaction. Keep the original observation and the version comparison. Run a separate diagnostic in the same `22` consumer, alternating its original load test binary and a temporary Go overlay. Use a calibration pair followed by 12 balanced pairs. Measure call, write queue, secured transaction and SQLite COMMIT boundaries with one monotonic clock. Check each measured store with the same read-only join. Distinguish a slow transaction from its waiting peers. Keep all late calls and separate the two binaries. Times inside COMMIT include driver work and scheduling. They do not identify an individual disk operation or explain an uninstrumented run.

## Isolate preview exports

The measured `63a764f` driver removed the developer replacement but cached its local pseudo-version in the invoking Go module cache. The Fons zip includes the public packages and implementation they need. A normal repository export at the same revision may contain additional files and therefore have a different Go checksum. A cached network version could interfere with the test or the test could affect another consumer. Preserve the original measurements. Give the fixture a disposable Go module cache, hydrate only locked dependencies from the local download cache, and use only the fixture’s file proxy for the preview. Turn off dependency resolution before builds. Do not change the public module path, install a dependency or clear the caller’s cache.

The original review checked the zip digest’s shape, lock files and agreement across application revisions. Independently reconstruct the pinned export from Git, verify its byte digest and both Go `h1` sums, and reject a consistent substitution across both consumers. Check the caller’s Fons cache before and after the run and exercise an isolated cache with no Fons entries. This concerns trusted test exports only. Public Go SDK distribution remains F4.

## Identify reused observations

The first application report lists 32 distinct A identifiers. Make the links checkable down to existing named race tests and native report fields. Verify the union against both acceptance tables. Only a full archive supplies Windows fields and the combined Linux race report. Require the joined references when reviewing that archive. E04 covers local identity expiry only. The remote policy variant of A04-03 has no configured service. The A09-04 cross-source restriction belongs to the workspace. The A12-01 evidence is limited to amd64. These qualifications must survive any report export. Do not add another workload or alter any A verdict.

## Reproduce the combined test references

The combined Linux race pass already runs once for native evidence. Its old archive lists the tests, yet recreating that list needs the matching deployment binaries and several fixture settings outside the old script. Supply one repeatable entry point. Check the existing F2 and F3 parent digests and rebuild their five fixture binaries, including the previous release. Run the existing combined command once. Validate names with the F2 event parser, bind the report to the log digest and retain package names for disambiguation. Keep the standalone timing tests separate. This changes evidence collection only.

## Reconcile the requested targets

A join between result values and journal rows alone can miss two consistently wrong copies of an ID, or an eight-row batch assembled from the wrong requests. In the same E02 post-shutdown check, independently enumerate the expected target groups from the declared input. Require exactly one successful receipt with the right application, scope, version, target and retry window for each group. Compare its ordered result with the actual owner rows. Keep analysis outside the timed interval and do not change request counts. Reports through `63a764f` used only the earlier join.

## Checks before remeasurement

The `63a764f` Linux run passed F1, F2a, short processor pressure, F2, standard F3 and all eight application checks. Its five deployment binaries matched a separate rebuild for the race pass. The isolated build reproduced all five consumer binaries and both sets of module checksums with no Fons entries in the source cache. With the SQLite dependency removed from that simulation, it failed locally. A digest of all 1,235 existing Fons cache files was unchanged. No files were cleared.

Two existing disposable application stores passed the stricter target check. Four in-memory changes were rejected, covering a wrong key in both owner and receipt, reordered batch members, a wrong idempotency scope and incorrect retention. An unmodified and an instrumented process each passed the same 5,904-row reconciliation. The latter recorded 1,872 ordered write traces. These tool checks are separate from the subsequent measured series.

## Separate E02 storage waits from the writer queue

The `fb0f0cd` application passed its 12 rounds. One burst of eight slow calls during the second workload still warrants a closer look. Keep every unmodified result. On Linux, extend the diagnostic overlay in a disposable vendored tree to time SQLite checkpoint, file sync and write calls alongside the original write markers. Reconcile each database with the same external reader. Count overlap with a request's own COMMIT and with earlier commits during its queue interval. Intervals may nest. Elapsed time includes scheduling. No database contents, file names, paths, descriptors or source from the dependency will be in the report.

Compare the default automatic WAL checkpoint threshold with 256 and 4,096 pages, keeping FULL and the E02 load fixed. Use one calibration then two sets of all six process orders, reversing the order of the second set. Retain slow intervals and aggregate counts. Record how many writes reached 100 ms and how much of each call overlapped sync and checkpoint work. Storage timings from instrumented builds cannot explain any particular uninstrumented outlier. A change would have to help across loads without sacrificing safety or lightweight defaults.

## Isolate the notebook owner's index cost

The `fb0f0cd` E02 version matrix showed lower median rates in app 2 than in app 1 with SDK 2, including 409 versus 491 eight-row commands/s. The second migration adds a virtual byte count and a covering index including the whole text. A version comparison cannot isolate this cost. In a disposable build keep SDK 2, the full input, FULL synchronization, the default checkpoint setting and both existing migrations. Compare the unchanged app with a narrow latest-revision index and with reverse traversal of the existing primary key. Use one temporary additional owner migration in the latter two arms. The public SDK does not decide schema or retention for an owner.

Reuse the same E02 load and final join. Use one calibration and two sets of the six orders. Verify the query plan and count the file, index and overflow pages after shutdown. Compare rates and tail variation by mode. A trial must preserve the existing migrations and recovery path before it can ship. No production deployment is modified.

The Linux parent also reads child resource counters on either side of each existing test process. Output blocks include setup, shutdown and the small timing export. They describe whole-process accounting on this filesystem. They cannot attribute a request to physical writes or prove controller latency.

Selection requires complete replay and retention checks, no weakening of FULL or the writer limit, fewer pages and a repeatable gain in batch writes. Check the other three workloads and slowest calls before choosing. Prefer an existing primary key over a second index if it serves the same bounded lookup without a sort and the extra index has no demonstrated advantage. Do not edit applied migration text or reuse a release pin. A new layout needs a forward revision, a tested intermediate application and retained rollback copies.

Across the first 12 measured runs per arm the original index used one overflow page per 1,024-byte body. The narrow layout improved eight-row batch rate in 12 of 12 matched processes and the primary key in 11. Both saved over 60% of final database bytes. The primary key had more variation. Keep these results. Repeat three sets of the same six permutations in both directions with different starting orders. Compare all 48 measured processes per layout and report outliers by workload before selecting the migration.

## Preserve the intermediate application

Do not fold a smaller owner index into the second migration. Use an explicit third application revision for a layout change. Keep the original binary and checksummed schema at each step. Retain the first and second exports from `4eb3179` and `fb0f0cd`. Assert that the SDK 2 archive built from the new checkout is byte-identical under the same version prefix. This isolates the owner's change from the SDK. Extend the [consumer driver](../../../../tests/f3/notebook.py) from two to three app versions with the same two SDK previews. Both later apps must reject the older SDK before opening storage. Keep the same optional Web and headless profiles, budget checks, A-case mapping and native gates.

Verify the 1 → 2 → 3 path on offline copies. Reject a direct jump and downgrades. Check both the version selected and the schema after the existing interruption, then resume. Replay every original command and result including a 1,024-byte body. Confirm lookup plans, history pruning and rollback copies at both steps. Use all 24 orders of the four supported application and SDK pairs for E02 after one calibration per pair. Repeat phase measurements with the latest application. The published source of an older app or SDK remains available by exact revision. These preview exports are local test fixtures.

## Use the existing primary key for point history

Across four balanced series (48 measured processes per layout), keeping just the primary key raised the median eight-entry batch rate from 423.32 to 517.61 calls/s. Pooled p99 fell from 51.80 to 33.17 ms and median within-process rate CV from 8.10% to 6.00%. A second index without bodies reached 493.40 calls/s and 40.38 ms. The primary key gave the smallest fresh database and avoided a duplicate write for every item. Use it for revision 3. SQLite can walk the primary key backwards for an equality filter on item. Require an indexed search without a separate sort on the upgraded copy.

Keep the contrary observations. The burst p99 rose from 44.91 to 50.02 ms. Single-write and burst variation increased. The owner migration frees pages for reuse without promising immediate truncation. Do not introduce a vacuum, durability change or new framework index. Repeat with the three released application sources and both SDK archives to check transfer.

The owner preflight passed both vet profiles, three runs of the embedded tests with the race detector and the Web-tagged tests. The two previous SDK exports ran both offline steps with the new local consumer. Both checksums matched the migration text. Both cuts resumed. Replaying all four commands, even after pruning, left one receipt per command. Both rollback copies reopened. Incompatible pins, contracts, missing windows, altered bindings, schema checksums and a skipped revision were refused. The six exported builds and native reports are checked separately.

## Read the waiting intervals in the existing diagnostic

In the first application 3 run, the second burst round had nine calls at or above 100 ms and p99 of 221.04 ms. Keep it in the record. Do not infer a storage fault from the uninstrumented result. Use the existing monotonic markers on the two measured revisions to partition queue time. For each slow write intersect its wait with earlier writers' reservation through the epoch check, callback and COMMIT intervals. Keep uncovered time separate. Report totals as a fraction of cumulative waiting time, so results include the cost to each caller. Count the rounds containing these delays. Never sum concurrent callers to estimate elapsed test time or treat a timing correlation as a device measurement. No extra probe or new acceptance gate is needed.

## Follow up the clustered tail

On `386a352` all 100 E02 stores reconciled. Pair 32 improved the batch rate against 22 in 23 of 24 process pairs and median round p99 in 22. It still had 31 burst calls of at least 100 ms in three processes, 22 in a single round. Pair 22 had three such calls. Neither half of the separate 12-pair timing run on 32 repeated a 100 ms call. Keep the unmodified, instrumented and calibration results separate.

Reuse the [same test and timestamp overlay](../../../../tests/f3/notebook_phases.py) and [external clock](../../../../tests/f3/wake.py) on Linux. Fix two independent series of 24 alternating pairs after one calibration pair per series. Reverse the starting order on the second series. Compare the original application 3 test binary with a disposable build carrying more detailed phase markers. Keep all measured calls and reconcile every database even if there are no slow intervals. Retain existing release locks and durability. The overlay must not enter an SDK archive or production dependency list.

Split the transaction interval into control and retry checks, owner callback, result checks and receipt insertion. Correlate slow calls with earlier writer intervals, driver file reads, writes, syncs and checkpoints. Include independent scheduling gaps, CPU throttle intervals and device counters on the same monotonic clock. Expose no SQL values, targets, file names or credentials. Retain input and patch digests, thresholds, counts and intersections. Overlap can show how a pause spreads but cannot establish a unique cause. A performance fix requires evidence across profiles without changing the trust, commit or recovery boundary.

## Final results and limits

The [Linux comparison](../../../f3-application.md#app-load) held SDK 2 fixed. Using the primary key increased median batch throughput from 429.17 to 519.48 calls/s while pooled p99 fell from 39.98 to 31.44 ms. Median within-process rate CV fell from 6.59% to 4.26%. Pooled rate CV increased from 11.07% to 11.59%. This change saves work on every insert and shrinks new databases. It does not bound slow bursts or reclaim space already allocated by the previous version.

All 100 databases in the two additional clock series reconciled. Eight rounds contained all 174 timed burst writes of at least 100 ms. Waiting took at least half of 171 of them. In the [second series](../../../evidence/f3/amd64-application-20261226/diagnostics/application-clock-2.json) one 1,770.30 ms request spent 1,760.44 ms waiting and overlapped 32 file syncs for 1,680.62 ms. The longest unmodified burst call across both series was 136.81 ms. Timings include scheduling and probe cost. The opt-in Web optimization applies only to the fixed built-in replacement. The SDK retains a separate commit for every application command. An owner can define an atomic batch when its rows must succeed together.

The [combined race run](../../../evidence/f3/amd64-application-20261226/diagnostics/linux-combined-race.json) passed 888 tests including subtests in 25 packages with no skips. The 43 E references resolve to 32 distinct A cases backed by 78 named tests and the native fields. The [separate build](../../../go-preview.md) reproduced the measured program digest outside the checkout. The default Linux amd64 CLI retained all 151 packages and all 8,122,633 bytes of `a828c09`.

## Earlier evidence and limits

The [diagnostic evidence](../../../evidence/f3/amd64-recovery-20261226/diagnostics/external-application.json) for `86c8014` and `c75ee01` shows the same declaration and migration count through the package import. The consumer builds were byte-identical. Copying the example into `example.org/consumer` failed on its direct import of `fons.dev/fons/internal/core` in both cases. The root Go module offered only `examples/headless` as an importable library outside `internal` under the two tested tag sets. At those revisions E01 was `blocked`. The local dependency substitution intentionally omits SDK distribution.

The [`6d5ddb2` repeat](../../../evidence/f3/amd64-recovery-20261226/diagnostics/external-repeat.json) confirmed the same import boundary. The [evidence table](../../../f3-stability.md#external-evidence) links each proposal to earlier drivers and names the missing application observations. The [idle comparison](../../../f3-stability.md#idle-features) found a resident memory difference even without activating the compiled processor capability. E07 should distinguish build selection and activation. That revision did not complete the E checks.

### Additional observation for E07

Reuse the F2a program and dependency digests, the exported command client, the F3 peer's write and receipt checks and the existing active samples. Add the missing idle observations with the unmodified default program and the processor build, first with the feature omitted and then with `--processors` but no plugin installed. Use each ordering of the 3 arms once, in addition to a separate short calibration. Start each in a private directory with a fresh store. After one confirmed write collect 31 samples at 1-second intervals, without client traffic during the window. Recheck identity, the command and receipt, then require a clean stop. Observe the Host process alone. Record resident memory, OS threads, descriptors, sockets, CPU ticks, process write counters and files. Keep private identifiers and paths out of the evidence.

[All 18 processes](../../../f3-stability.md#idle-features) stopped cleanly. The 558 samples contained one socket and 10 descriptors each. The median process RSS was 11,232 KiB for the default and 12,878 KiB with the processor build started without the feature. In the shorter mapping check the median difference in pages mapped to the executable was 1,516 KiB. Keep dependency exclusion and activation costs separate in E07. Linux counters in short windows cannot prove absolute absence of CPU use or engine allocations.

### Host isolation and process-wide resources

In `c75ee01` the [Redis adapter](../../../../internal/storage/redis/client.go) called the driver's process-wide `SetLogger` once. This prevented a failed connection from writing an endpoint to stderr. It also silenced unrelated go-redis clients in that process. The [decision](../../implemented/architecture/2026-12-24-offline-storage-errors.md) applies to a dedicated data program. Neither the default executable nor the Web-only build includes this adapter.

In the [first 12 processes](../../../evidence/f3/amd64-recovery-20261226/diagnostics/adapter-logging-first.json) every independent client received the injected error. In each of the three `c75ee01` processes that tried opening the missing cache, the unrelated client's log callback count fell from 1 to 0. On `86c8014` and in all processes that omitted the adapter, the count stayed at 1. One control showed 1 and 3 dial attempts. The pinned pool can start an asynchronous probe when connection failures reach the pool size. Repeat with two slots and one failed operation per new client, below that threshold. Compare error and logging counts separately.

The [12-process repeat](../../../evidence/f3/amd64-recovery-20261226/diagnostics/adapter-logging.json) produced exactly one attempted connection per independent operation. The log counts matched the first run. All operations still returned the expected error. These are synthetic failures in separate instrumented processes. They demonstrate shared driver state on `c75ee01`. They do not affect the two-process result.

The correction moves the process-wide choice to dedicated programs and sanitizes each adapter dial failure before logging. The [regression](../../../../internal/storage/redis/client_linux_test.go) checks the same application logger after failure, after a successful open and after closing a real cache connection. This proves a specific logger interaction. E05 still needs independent application evidence for any broader claim.

## Pin the current export when internal sources change

The offline Go module archive includes the internal workspace sources even though the notebook excludes that package from its dependency graph. The attached-store change therefore changes the export. A new consumer must test the exported module of its measured candidate. Keep application 1 and 2, SDK 1, and the earlier SDK 2 export as immutable references. If an export with a common version prefix is byte-identical to the earlier SDK 2 module, reuse the earlier pin. Otherwise build all three callers against the measured commit as SDK 2. The protocol stays `go/preview.2`. Verify the complete zip, both module checksums, the lock files and actual builds as before. Reject stale pins and archive substitutions. Keep the [old evidence](../../../f3-application.md#external-app) reproducible.

Narrowing the archive or ignoring changes to unused code would change the release inputs. Always using a new version would change the historical binary even for a documentation-only edit to the recorded release. Reuse the same six-pair matrix and do not add a runtime comparison.

Preflight reproduced the earlier six archive pins and case references. With the staged source tree, all SDK 2 builds select the new export. SDK 1 remains at `4eb3179`. The platform reviewer now also rejects substituting the previous SDK 2 pin and matching locks into all three new builds.

## Recheck both platforms and the independent client

The [integrated run](../../../f3-attached.md#external-app) used `68dabfc`. E01–E08 passed on Linux, including the two conditional capabilities. The joined index matched 43 references to 32 A cases and 78 named tests in a race suite of 889 passing tests, with no failures or skips. Windows ran four assembly and four embedded client cases. The preflight on `6a9c11b` lacked the two extended Linux reports and supplies no complete case index.

The [E02 repeat](../../../f3-attached.md#app-load) reconciled 100 stores. The timer comparison reconciled another 26. The initial 249.85 ms batch p99 remains separate. In the timed groups all eight writes taking at least 100 ms spent more than half of their time in the queue. The comparisons support keeping the primary key for revision 3. Batch rate CV and burst p99 still rose relative to revision 2 on this run.
