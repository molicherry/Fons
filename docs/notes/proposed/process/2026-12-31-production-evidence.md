# Agent Note: Rehearse the production review on the measured amd64 revision

Status: proposed

English | [简体中文](2026-12-31-production-evidence.zh-CN.md)

## Problem

The [production policy](../../../../tests/qualification/production.json) names seven decisions. Earlier [release checks](../../implemented/process/2026-12-29-production-release-controls.md) establish the private byte set and a transient signing exercise. They cannot show whether a later revision still reproduces the kits, whether recovery works after losing local state, or whether an operator can distinguish a new build from an approval.

## Proposal

Bind the two standard native runners to the exact pushed `feat/f4.3` revision with read-only permissions. Keep PR and `main` verification. Run a separate opt-in Linux endurance check with the pinned userspace, disk diagnostics, paired HTTP client and existing F2 and F3 tests. Reuse the previous client, package, install, recovery and API checks. Collect only allowlisted observations.

For each condition, separate testable inputs and remaining decisions. Review notices, module integrity, compatibility, private artifacts, target support, keys and recovery against pinned evidence. Rehearse role separation, durable sequence and revocation checks, interruption, recovery and key-version mismatch with disposable data and test-only keys. Reject incomplete and inconsistent inputs. Do not publish, authorize distribution or create a stable API promise. Keep the retained packages, dependency locks and historical evidence intact.

Exercise the SDK and processor verifiers in separate Python processes. Both import a module named `native`. Sharing the module cache selected the wrong Host in initial runs. Rebuild the shipped Releasebook revision 1 from the retained SDK, verify its executable pin against the runtime kit, then upgrade a copy of its data to revision 2 built with the current SDK. Test the original rollback point without switching any real installation.

In [Windows run 52922567151](https://github.com/molicherry/Fons/actions/runs/52922567151) the SCM controller could not begin its deliberate writer transaction. An ordinary worker had the SQLite lock before the controller requested a stop. Give the test controller a one-second SQLite busy handler on a dedicated read/write connection to the existing file. Check the setting and require a successful transaction before measuring the stop. Leave the service, the 400 ms pre-stop and 150 ms post-request holds and the [five-second shutdown limit](../../implemented/architecture/2026-12-24-workspace-stop.md) unchanged.

The Linux F2a command also exhausted a 600-second process watchdog during a serial race build and test of all packages. Its last open package was testing Wasm after the plugin package finished. Keep the ten-minute Go timeout for each package, allow up to twenty minutes for the entire serial race command and retain the original limits for every other command, guest, shutdown and performance measurement.

The emulated PostgreSQL guest also hit its 15-second readiness limit during crash recovery after `pg-stage/extra`. Separate server startup from the subsequent recovery assertions. In a separate `pg-ack` comparison the fixed 20 ms poll attempted 180 connections before timeout. The server logged 138 startup refusals. Exponential backoff needed 13 attempts and 4.719 s. Waiting for a log phrase took 3.808 s and one attempt but would depend on the server's log wording. Use a 20–320 ms interval after failed connections only in the single-vCPU guest. Keep the 15-second readiness limit, require actual SQL and report the attempt count. Retain the interrupted image counters even on failure. Keep all device barriers, SQL durability settings and operation checks.

The current SDK job tests protocol admission and recovery on both amd64 platforms. Its independent mixed-workload and CLI/editor handoff observations were still Linux-only. Exercise the existing notebook client and F3 checks against the selected full module on both native runners. Rebuild both profiles, compare their digests with the SDK job, record the dependency graphs, test isolated processes and retain only the measured timings, counts and public identifiers in a separate report. Verify it against the parent job. Keep Linux process accounting and the A-case join in their original scope.

The pinned notebook load test also uses the Go runtime clock, which [previously returned zero for a Windows HTTP request](../../implemented/testing/2026-12-24-f3-native.md). On Windows, after checking the original application binaries and imports, substitute the timing calls of the temporary test driver only. Record its original and instrumented digests and the native counter frequency. Reject invalid intervals. Preserve all calls, assertions and budgets.

[Windows run 52955712331](https://github.com/molicherry/Fons/actions/runs/52955712331) measured all 2,304 workload calls but reported zero microseconds for a separate backpressure check. Include just that interval in the counter measurement and verify the recorded tick difference against the original test's microsecond log. Keep the authorization expiry clock and one-second rejection limit intact.

A local application run exited with little disk space left and no visible Go test result. Its repeat succeeded. The cause is undetermined. Discard old client and upgrade caches before building the independent application with a fresh cache. On a Go test failure retain the exit status, report free space and identify known test, workload and failure locations without printing captured client output.

The archive audit and the receipt history can both pass even when a stale client races a withdrawal. Join those checks in a private read exercise. Reuse the [two-archive staging and interruption test](../../../../scripts/review_f4_test.py) at the retained revision. Bind the six audited file names, lengths and hashes to the signed review. Require the independently witnessed selected state before and after checking a local copy. Exercise a withdrawal during retrieval, a withdrawn selection, a changed file and a stale replica. Re-read all six originals through the repaired replica with the signers offline. Do not create a public retrieval or publication path.

The initial Releasebook check migrated a database copy outside the installer. The retained installer binds one exact Go module. It must refuse an application linked to a later module, even under the same preview contract. Exercise a separate amd64 installer build bound to the two manifest digests and the exact replacement module version and sum at compile time. Use the reviewed first package and a reproducible second package. Reuse the existing installer, independent digest check, dependency checks, locks, migration, selection, rollback and removal operations. Reject partial pins, relabelled packages, unrelated programs and changed snapshots. Keep the retained build at its original revision and verify both tool source identities. Do not distribute the exercise build or enable another module by default.

During a local `9bae452` check, the built-in SQLite writer exceeded both latency budgets with eight clients. Another run exceeded p95 after the fifth three-processor reactivation. Both executables match `40d5627` byte for byte. Retain the rejected trials and measure these paths independently of the HTTP workloads. Add an opt-in `[processors]` run on a standard Linux amd64 runner. Reuse F1, three F2a rounds, the previous executable, and both A12 processor suites in the offline environment. Require the original binary pins, source inventory, budget checks, short and extended observations, and independent verification of the downloaded reports. Keep production inputs and the regular workflows unchanged.

The first A09-05 run with `9bae452` recovered the authoritative second revision but returned the old cached projection on replay. Test a fresh Redis connection explicitly after the controlled outage, then require the same immutable receipt, the same SQL revision and a real second-revision cache hit. Retain the 25 ms speculative refresh and 150 ms durable-response budgets. Compare with an instrumented test copy. Reject any approach that waits longer in the command, hides an invalid endpoint, or accepts stale data as a recovered cache.

Also compare the existing connection checks with a pipeline of the same five read-only checks in the optional cache adapter. A fresh connection must still reject bad settings, permissions and a facts database before any cache read or write. Keep facts connections unchanged. Measure reconnection and replay separately. A faster probe alone cannot prove recovery.

In a combined suite, the first direct Get after the pause reported the dependency unavailable. Permit one more direct check only on a dependency error or deadline while the test context is valid. Record the first error. Both probes retain the normal 75 ms limit. Fail immediately on a miss, an invalid entry, or an incorrect post-replay result. Do not retry the command in the Host.

The Linux invocation suite at `3906e21` rejected two over-budget Wasm rows. Substituting those rows in a passing report showed that the offline processor review accepted the inconsistent result with either value of the stored pass flag. Reuse the F2a calculation for all four variants and 72 rows. Compare the reviewed guest pin, verify each stored flag and reject missing variants, duplicate cases, invalid numbers, hidden errors and over-budget rows. Keep the original thresholds and retain complete failed results. This changes the reviewer and test code only.

A [container startup failure](https://github.com/molicherry/Fons/actions/runs/53050188714/attempts/1) happened before checkout. Port 55432 was occupied on the Linux runner. Request a dynamic host port for the pinned PostgreSQL service, validate the assigned port before setting the disposable test connection and keep it local to the F0 step. Retain the local development default and the same coverage and tool requirements. Check the workflow with actionlint and verify the original evidence in a new native run.

The [original job](https://github.com/molicherry/Fons/actions/runs/53050188714/attempts/2) passed on its second attempt. Actionlint 1.7.9 required a string key in the service port map. Running the selected shell block with a stub consumer accepted four valid assignments and rejected twelve missing or malformed assignments.

## Alternatives considered

Republishing the private candidate would conflate build and distribution decisions. Updating old manifests would break reproducibility. Keeping signer state only in memory cannot exercise recovery across process restarts. Running every long comparison on every branch push wastes shared runner capacity. Retrying the entire Windows job cannot prevent another collision. Skipping the intentional write lock would omit the busy shutdown case.

## Acceptance criteria

Verify the revision, events, both native targets, package identities, default CLI and database durability. Recompute measurements from raw rows. Check duplicate, reordered, mismatched and stale decisions, interrupted state changes and recovery without the publisher. Verify that missing owner decisions, deferred targets and untested physical guarantees remain visible. Keep real keys, private packages, database locations and service logs off the public branch.

## Risks

Runner images and storage change. A simulated restore cannot prove physical durability. A private module mirror cannot prove control of public infrastructure. No fixture may replace the independent trust source, time, latest approved state or actual operator approval.
