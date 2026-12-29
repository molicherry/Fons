# Agent Note: Recheck the merge result on amd64

Status: implemented

English | [简体中文](2026-12-29-mainline-amd64.zh-CN.md)

## Problem

The branch with the [application kits](../../../f4-apps.md) has diverged in scope from the F0 baseline on the default branch. Several native workflows run only on the old acceptance branch. Historical [release verification](../../../f4-production.md) checks exact workflow files, program sources and ancestry.

## Decision

Preserve every ancestor with a merge commit. Run read-only checks on the proposed merge and on pushes to `main`. Reuse the existing Windows F2a and F2/F3 checks, Linux builder comparison and offline review. Use a new entry point for the measured F4 programs and both application kits. Check the event, repository, checked-out commit and base, and compare measured bytes to the existing reports. Keep the old release workflows and observations intact. Export bounded reports only from the new jobs. Run the longer Linux database and recovery checks on the actual integrated commit, separate from the hosted checks.

Trigger [processor](../../../../.github/workflows/f2a-processors.yml) and [workspace](../../../../.github/workflows/f2-workspace.yml) acceptance independently. Calling both from a single workflow in [the first PR run](https://github.com/molicherry/Fons/actions/runs/52484095477) assigned one run ID to two jobs. The [F3 reviewer](../../../../scripts/review-f3.py) requires two distinct runs. Preserve that check. On PRs targeting `main` and pushes to `main`, run both suites even when the changed paths exceed GitHub's comparison window.

Keep every F0 Linux case. Give the amd64-only run a distinct registry identity and verify the operating system and CPU. Omit the Windows ARM64 cross-build only in this mode. Preserve the original full registry and the blocked native verdict. Keep the default executable unchanged.

## Alternatives considered

Rewriting the three measured workflows would invalidate the input checks. Squashing would discard the history required by the SDK and migration probes. Running a contribution with write permissions would give tests unnecessary repository access.

## Verification

[The workflow](../../../../.github/workflows/mainline-amd64.yml) passed actionlint 1.7.9. Eight event, system and artifact tests passed, including swapped merge parents, incorrect run identity, substituted kit bytes, fresh database copies, duplicate digests and altered replay counts. All 22 F0 evidence tests, four schema checks and 22 note tests passed. The [amd64-only mode](../../../f0-prototypes.md) kept the native verdict blocked. Retain separate PR and push run IDs with their actual commit IDs. A workflow definition alone does not establish a native pass.

[The first Windows job](https://github.com/molicherry/Fons/actions/runs/52484095477/job/162365653730) reached the new report comparison and failed. A fresh SQLite database carries a new execution identity, so its rollback copy digests vary. Use the existing [E08 upgrade verifier](../../../../scripts/review-f4.py) to require distinct SHA-256 values and exact transition results. Still compare every stable field, package byte, program digest, SDK report and run identity.

On [the third PR revision](https://github.com/molicherry/Fons/actions/runs/52485745465) the unchanged F1 workload missed the 250 ms p95 ceiling twice (269.49 and 338.85 ms, zero errors). The earlier observations were 7.2 and 7.0 ms. Eight local checks passed, including four on the workspace disk (p95 14.95–25.49 ms). They do not establish a cause. Respect an explicit short private F1 data directory for disk-backed checks. Select a separate fixed runner filesystem when available before measuring. Record the filesystem and synchronization probe separately. Disable Go cache restoration on this Linux job to reduce concurrent disk activity. Keep WAL, FULL synchronization, concurrency, sample count and the single-run gate. Do not promote a best-of series.

The [Ubuntu SDK rerun on AWS](https://github.com/molicherry/Fons/actions/runs/52485380971/job/162369929492) failed the comparison with the Azure observation. Record the actual kernel for mainline checks. Limit the additional Ubuntu profile to the observed AWS kernel and match all other system fields, tool and program hashes, independent client results and compiler controls. Historical qualification retains the exact platform and stays separate.

## Consequences

Hosted images and performance vary. Retain failures and rerun the same assertions after correction. An automated run grants no release authority. ARM64 stays deferred.
