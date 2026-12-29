# Agent Note: Qualify measured amd64 operating environments by profile

Status: implemented

English | [简体中文](2026-12-29-amd64-platform-matrix.zh-CN.md)

## Problem

The [release design](../../../design.md#section-11) asks for minimum systems and services. A compiler target does not identify a running kernel, dynamic loader, file system, browser or database.

## Decision

Record the exact native environments behind the F3 and F4 results. Exercise an independent Go client and the default CLI on Windows Server 2022 and Linux, including a second Linux environment when available. Separate packaged bytes, native source builds and optional service coverage. Require evidence for every advertised combination, with ARM64 deferred.

The Ubuntu 24.04 native result differed from the Debian build with the same source, Go version, program size and ordered package graph. Compare the content of compiled archives on both systems. Separate packages using cgo, their dependents and the rest. Build an otherwise identical diagnostic control with cgo disabled. Keep the original release flags, hashes and workload limits. The control is not authorized for deployment.

Keep this diagnostic in a separate index linked to the native reports. Check both original program hashes on each platform offline and reject a changed control or a change outside the cgo dependency chain. Recheck the release evidence on branch changes to any product input or underlying F3 and F4 checks.

Test a second kernel separately with the existing F3 virtual machine inputs. Boot the private Linux programs twice on a fresh virtual ext4 volume. Require the original receipt and value after a clean unmount and cold boot. Use a temporary unprivileged application identity with isolated credentials. This supplemental probe cannot lower the native kernel floor, qualify physical storage or authorize an extra release profile.

## Alternatives considered

Declaring every OS above a Go version floor would extend A07, A11 and A12 claims to untested systems. A single component list would incorrectly allow combining independent measurements.

## Verification

The [support matrix](../../../f4-support.md) records nine exact amd64 profiles. [Native clients](https://github.com/molicherry/Fons/actions/runs/52442317256) on Windows Server 2022 build 20348 with NTFS and on Ubuntu 24.04 passed, as did Debian 13. Only Debian and Windows reproduced their respective private package bytes. The default dependency counts remained 151 on Linux and 168 on Windows. The offline check rejects changed service versions, mixed combinations and unsupported claims. It reuses the original F3 service records.

Both Linux programs require `GLIBC_2.34`. [Isolated userspace checks](../../../evidence/f4/amd64-review-20261229/userspaces.json) on kernel 6.18.64 reached CLI help and a notebook write with restart on AlmaLinux 9.9 and Ubuntu 22.04. Debian 11 with glibc 2.31 refused both. The initial assertion expected lowercase text. Checking the original owner transformation showed that `TRIAL` is the correct value. The repeat checked that value on write and reread without changing either program.

The [compiler comparison](../../../evidence/f4/amd64-builds-20261229/index.json) reproduced both native pairs and matched all four Go tools. The two direct cgo archives differed. The 138 and 140 independent archives matched, as did both controls. [Offline tests](https://github.com/molicherry/Fons/actions/runs/52446456135) also refused a modified control, a changed independent group and an attempt to mark diagnostic bytes for release. The host differences prevent blaming one C compiler version alone.

Two fresh ext4 disks independently produced the same [virtual boot result](../../../evidence/f4/amd64-guest-20261229/reboot.json). Linux 6.12.117 and glibc 2.41 returned an identical receipt after each cold boot. The application value remained at revision 1. The profile matcher refused this combination as a native package claim. The Windows [workspace regression](https://github.com/molicherry/Fons/actions/runs/52444095874) at `19abb71` passed SQLite and PostgreSQL lifecycles, SCM shutdown, lock release, separate-account denial and all 14 application checks.

A separate CLI pass matched all nine profiles and refused 19 claims with missing, duplicated, mixed or unmeasured fields. All refusals left the requested output absent. The Linux and Windows resource table agrees with both F3 controller reports and their [test machine requirements](../../../../tests/f3/budget.json). Deployment capacity still requires a local check.

## Consequences

Hosted image patches can change. A minimum observed combination only qualifies the named profile. Virtual media and controlled shutdown do not establish physical power loss behavior.
