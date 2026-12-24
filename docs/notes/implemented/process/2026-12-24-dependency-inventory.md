# Agent Note: Inventory dependencies by build profile

Status: implemented

English | [简体中文](2026-12-24-dependency-inventory.zh-CN.md)

## Problem

[O02](../../../detailed-design/README.md) leaves the Fons distribution license with maintainers. The dependency review can proceed independently. A checksum in go.sum does not establish that a package was selected. Web runtime dependencies appear among development dependencies and Go also vendors packages and time zone data.

## Decision

Record the Go 1.26.0 package graph for each supported build combination on the scoped amd64 targets and the independent WASI example. Bind selected modules to version checksums and reviewed license and notice hashes. Compare the locked Web build graph with all three package locks. Distinguish distributed runtime inputs from build and test tooling, optional platform packages and separately operated services. Verify embedded zoneinfo against the locked toolchain. Keep collection outside the Host and never select a Fons license or fetch new dependencies during the check.

## Alternatives considered

A flat dependency list cannot tell a minimal deployment which notices apply. A registry label alone can omit upstream notices for translated C or bundled code. Adding a dependency scanner to the Host would expand every default binary.

## Verification

The [offline check](../../../third-party.md) passed on Go 1.26.0 linux/amd64 in the development tree and an independent checkout with fresh Web installs. Both exports were byte-identical across all 41 notice files and their index. Sixteen Go profiles cover 21 external modules and toolchain inputs. Three Web projects include exactly three shared runtime dependencies. The default Linux and Windows package-list hashes still match the F2 records. A service-only import changed the ordering of its three package lists and the previous draft correctly rejected them. Four automated tests cover missing or altered entries, linked or missing notices, duplicate metadata, and changes to actual Web release files.

## Consequences

Compiled inputs can differ from the final linked symbols. A single upstream notice may cover components beyond this build. Preserve qualifying remarks. Third-party texts remain in their original language. Do not infer legal approval, binary redistribution rights for external services, minimum OS support or native qualification of another architecture.
