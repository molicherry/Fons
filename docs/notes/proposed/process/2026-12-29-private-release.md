# Agent Note: Review and stage a paired private release

Status: proposed

English | [简体中文](2026-12-29-private-release.zh-CN.md)

## Problem

One valid preview ZIP does not establish a compatible pair. A cross-build also cannot attest native execution. The operator needs to verify the exact programs, SDK, upgrade evidence and release limits together before handing off any private candidate. Preserve AR01, AR06, AR09–AR12 and the [full release gates](../../../implementation-plan.md).

## Proposal

Keep the small reports in a separately pinned index. Verify the exact F3 release inputs, two SDK probes, native Windows report and CI origin, independent cross-build, Linux handoff and both archives. Inspect fixed paths and lengths before staging to a new private destination. Preserve an explicit completion marker and verify the completed contents on a fresh read. Leave failed attempts isolated. Reject public promotion while the declared gaps remain.

Exercise independent origin verification with OpenSSH, an explicit namespace, an external allowed-signers file and a revocation list. Use only ephemeral fixture keys. The signing exercise covers a candidate manifest and grants no production signing authority. Do not add a network client, a publisher, a runtime key store or a dependency to the default executable.

## Alternatives considered

Reusing a package's own checksum as its trust anchor would allow a replacement of both files. Signing a Git tag before choosing distribution rights, names and principals could imply unsupported public guarantees. An offline staging exercise can test these failure cases without pushing a tag or exposing a package.

## Acceptance criteria

Reproduce the reviewed Linux candidate. Verify native and cross-built Windows bytes. Reject mixed sources, changed SDK or evidence, missing or swapped archives, copied cross-builds as native runs, damaged or unfinished staging, wrong signing identity or namespace, altered manifests and revoked signers. Ensure no output overwrites an existing destination. Check the preserved default package counts and binary hashes.

## Risks

Trust in a reviewed index still requires an independent channel. An origin check needs current trusted signers and revocations. Synthetic keys cannot supply that trust. Public naming, license, key custody, release origins, support limits and wider native qualification remain maintainer decisions or separate evidence. ARM64 stays deferred.
