# Agent Note: Upgrade a deployed notebook without a schema change

Status: implemented

English | [简体中文](2026-12-27-notebook-upgrade.zh-CN.md)

## Problem

[The earlier E08 exercise](../../../f3-attached.md#external-app) ended at application revision 3. A new SDK export changes the notebook executable digest. Rebuilding revision 3 cannot advance a database already selected by the tested revision 3 executable. There is also no measured code-only transition with the same owner schema. In [E02](../../../f3-attached.md#app-load) an eight-item call currently issues eight conditional inserts while other writers wait. Preserve AR02–AR04, AR08, AR09 and AR12.

## Decision

Advance the independent example to revision 4. Rebuild the exact revision 3 headless executable used in `68dabfc` and check its digest, SDK and app locks against the archived E01 record. Extend the existing E08 offline loop. With no new migration, a cut before selection must leave the entire old pair usable. After selection the old program must refuse the upgraded copy. Test replay, retention, downgrade refusal and rollback to the retained pair. Keep the current SDK protocol, ledger and default program unchanged.

Keep the original owner statements and transaction boundary. Two disposable implementations replaced the eight conditional inserts with one parameterized statement. Both preserved target authorization and rolled back on a short affected-row count. Neither reduced batch rate variation across repeated trials. Preserve the simpler checks on the live path.

## Alternatives considered

Skipping the previous digest or permitting same-revision replacement would weaken the release checks. An artificial schema migration would mask the missing no-DDL case. Grouping unrelated application transactions would change isolation and authorization boundaries.

## Verification

Reuse the independent load test, offline effect joins and SDK matrix. Keep the full HTTP four-profile order unchanged. Compare single, batch, mixed and burst calls in balanced fresh processes. Check stale middle entries, successful replay and preserved older copies. Do not copy A tests into the example.

In the Linux developer preflight, the first three executables matched their earlier E01 digests. Applications 1, 2, 3 and 4 advanced in sequence. All three interrupted selections resumed. Preserved copies 3, 2 and 1 reopened with matching receipts. Eight invalid pairings were refused, including a same-revision rebuild and the 2 → 4 jump. Only the code-only cut left the previous program able to replay on the interrupted copy. The [batch fixture](../../../../examples/notebook/notebook_test.go) covers a stale middle item, valid items on both sides, duplicate targets, non-ASCII data, replay and an escaped writer. The four embedded checks passed three default and two Web runs with the race detector. Both profiles passed vet.

The five compatible application and SDK pairs occupy each position six times in 30 E02 orders. Each pair runs before each other pair 15 times and immediately before it six times. The 100 full HTTP positions still match the earlier recorded order exactly. Keep the independent clean builds and measurements separate from these developer checks.

## Consequences

A more complex query may cost more for small batches. A code-only upgrade still changes the selected binary. Only the exact recorded offline transitions qualify. A retained copy cannot recover later accepted writes. Keep previous latency outliers.

## Paired batch check

In 24 alternating process pairs the eight-row change alone raised the pooled batch rate from 484 to 552 calls/s and reduced calls taking at least 100 ms from 32 to 17. Batch p99 rose from 46.10 to 47.33 ms, rate CV rose from 16.92% to 19.43% and the later burst p99 rose from 56.06 to 66.02 ms. Mixed and burst calls still used the original single-row path. Timing alone cannot attribute changes in those modes to the batch statement.

A second experiment moved single-item and batch text conversion to planning, then compared the planned IDs with the actual authorized target in Apply. The 24 additional pairs improved batch rate in 21 cases and p99 in 17. Pooled batch rate rose from 504 to 591 calls/s, but rate CV rose from 11.32% to 13.95%. Pooled p99 fell from 34.08 to 33.26 ms and p99.9 rose from 100.75 to 114.46 ms. Batch calls taking at least 100 ms rose from 14 to 29. Mixed p99 fell from 12.78 to 11.72 ms while burst p99 rose from 40.12 to 47.54 ms. Do not infer a cause for one stall from an uninstrumented process.

## Independent matrix preflight

The integrated run at `68f4c96` stopped in `build_set` after building pairs 11 and 12. The first compatibility check still used an unbound `path` after the profile loop changed. The Linux and Windows native short runs passed, but that Linux application report is incomplete. Select the headless executable by pair and profile for every startup check. Exercise the complete build matrix before collecting the replacement native reports. Keep both checkouts separate and join reports only for the same revision.

At `9364f96` all nine programs built and startup selection succeeded. The offline SQL check expected four rows but still listed the original three. It failed before the upgrade and browser steps. Derive the count from the exact four rows in item and revision order. A local fixture reconciled 5,904 workload rows and 1,872 receipts. Altering only the last UTF-8 item's body on a stopped test copy was rejected at the same row count. Both incomplete application runs stay outside the final evidence.

The corrected checks passed at `6ae102d` and again at [`fea5bee`](../../../f3-preview.md#external-app). All nine builds, three interrupted upgrades, three retained-copy rollbacks and eight rejected transitions were verified. The retired copy cannot supply writes made after cutover.
