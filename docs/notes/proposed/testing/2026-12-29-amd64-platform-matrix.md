# Agent Note: Qualify measured amd64 operating environments by profile

Status: proposed

English | [简体中文](2026-12-29-amd64-platform-matrix.zh-CN.md)

## Problem

The [release design](../../../design.md#section-11) asks for minimum systems and services. A compiler target does not identify a running kernel, dynamic loader, file system, browser or database.

## Proposal

Record the exact native environments behind the F3 and F4 results. Exercise an independent Go client and the default CLI on Windows Server 2022 and Linux, including a second Linux environment when available. Separate packaged bytes, native source builds and optional service coverage. Require evidence for every advertised combination, with ARM64 deferred.

The Ubuntu 24.04 native result differed from the Debian build with the same source, Go version, program size and ordered package graph. Compare the content of compiled archives on both systems. Separate packages using cgo, their dependents and the rest. Build an otherwise identical diagnostic control with cgo disabled. Keep the original release flags, hashes and workload limits. The control is not authorized for deployment.

Keep this diagnostic in a separate index linked to the native reports. Check both original program hashes on each platform offline and reject a changed control or a change outside the cgo dependency chain. Recheck the release evidence on branch changes to any product input or underlying F3 and F4 checks.

## Alternatives considered

Declaring every OS above a Go version floor would extend A07, A11 and A12 claims to untested systems. A single component list would incorrectly allow combining independent measurements.

## Acceptance criteria

Inspect binary architecture, Linux loader requirements and native server identity. Link pinned runtime, service, browser, dependency and default-size records. Refuse changed locks, wrong target, lower or unknown systems and untested combinations. Apply AR09 and AR12 without changing runtime behavior.

## Risks

Hosted image patches can change. A minimum observed combination only qualifies the named profile. Virtual media and controlled shutdown do not establish physical power loss behavior.
