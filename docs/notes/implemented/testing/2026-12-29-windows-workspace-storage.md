# Agent Note: Record Windows workspace lifecycle storage on the same runner

Status: implemented

English | [简体中文](2026-12-29-windows-workspace-storage.zh-CN.md)

## Problem

[The first workspace job on f05aa85](https://github.com/molicherry/Fons/actions/runs/52497593608/job/162411028757) timed out with 10,504 acknowledged events and effects out of 12,016. It reported zero worker errors. Five earlier successful runs with the same program took 57.206–99.715 seconds to drain. The original job omitted the volume role. [Processor comparisons](2026-12-26-windows-writes.md) ran on separate machines and cannot identify the failing job's cause.

## Decision

Select the existing separate local NTFS runner volume for the two F3 workspace lifecycle processes before testing. Leave F2, maintenance, recovery, system settings and default local runs alone. Compare the two volumes on this runner outside lifecycle timings. Keep the [mainline checks](2026-12-29-mainline-amd64.md) on the proposed merge and the actual push, including F0 on changes outside the original path filters.

## Alternatives considered

An unchanged repeat measures variability without explaining it. A longer deadline, fewer writes or weaker sync would change the contract. Global changes to Windows temporary storage would affect unrelated tests.

## Consequences

The [workspace job](../../../../.github/workflows/f2-workspace.yml) passes `--runner-data`. The [storage check](../../../../scripts/ci_workspace_storage.py) sets `TMP` and `TEMP` in each lifecycle child's environment and removes both isolated directories afterwards. Select storage first. Reuse the independent 256-write sync probe on each volume before and after the pair. Keep roles and nanoseconds even on workload failure. Timings never select the volume. The joint F3 review uses the measured source inventory to require both profiles and complete probes for new reports. Preserve the 120-second deadline, 12,016 initial events, independent task and event counts, cleanup, restart and release checks.

A scratch volume cannot establish a production guarantee or prove why a different runner stalled. Running F0 Linux checks on every change costs additional CI time. ARM64 stays deferred. The default framework stays unchanged.

## Verification

All 14 CI regression tests passed on Linux, including six for the default environment, isolation, failure cleanup, misplaced directories and invalid evidence. All workflows passed actionlint. Using `--runner-data` on Linux failed before report creation. The historical F3 review rejected a mismatched source revision as expected. Mock directories exercise the checks only. PR and main runs provide separate native Windows observations.
