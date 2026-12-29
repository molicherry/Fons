# Agent Note: Review and stage a paired private release

Status: implemented

English | [简体中文](2026-12-29-private-release.zh-CN.md)

## Problem

One valid preview ZIP does not establish a compatible pair. A cross-build also cannot attest native execution. The operator needs to verify the exact programs, SDK, upgrade evidence and release limits together before handing off any private candidate. Preserve AR01, AR06, AR09–AR12 and the [full release gates](../../../implementation-plan.md).

## Decision

Keep the small reports in a separately pinned index. Verify the exact F3 release inputs, two SDK probes, native Windows report and CI origin, independent cross-build, Linux handoff and both archives. Inspect fixed paths and lengths before staging to a new private destination. Preserve an explicit completion marker and verify the completed contents on a fresh read. Leave failed attempts isolated. Reject public promotion while the declared gaps remain.

Exercise independent origin verification with OpenSSH, an explicit namespace, an external allowed-signers file and a revocation list. Use only ephemeral fixture keys. The signing exercise covers a candidate manifest and grants no production signing authority. Do not add a network client, a publisher, a runtime key store or a dependency to the default executable.

## Alternatives considered

Reusing a package's own checksum as its trust anchor would allow a replacement of both files. Signing a Git tag before choosing distribution rights, names and principals could imply unsupported public guarantees. An offline staging exercise can test these failure cases without pushing a tag or exposing a package.

## Verification

Reproduce the reviewed Linux candidate. Verify native and cross-built Windows bytes. Reject mixed sources, changed SDK or evidence, missing or swapped archives, copied cross-builds as native runs, damaged or unfinished staging, wrong signing identity or namespace, altered manifests and revoked signers. Ensure no output overwrites an existing destination. Check the preserved default package counts and binary hashes.

[The pinned review](../../../f4-release.md) at `98d6432` verified all five records and both original reports in the Windows Actions artifact. The Linux ZIP and original report were byte-identical after rebuilding at `fea5bee`. Staging existing packages and rebuilding offline produced the same five release files. The release manifest SHA-256 was `78fe894abf52415492fef8fd230a2d1452328bde906291f7c943fa2e1acca006`. Both ZIPs passed separate extraction checks. The [reviewer](../../../../scripts/review-f4.py) refused `--require-public` with seven outstanding gates.

[The failure rehearsal](../../../../scripts/review_f4_test.py) rejected altered reports, a cross-build posing as a native check, a changed member, substituted or absent archives, links, overwrites and a failure before writing `READY`. The expected OpenSSH identity and namespace succeeded with a temporary fixture key. Changed bytes, an unrelated namespace, the wrong principal and a revoked key failed. No signing key was retained and no official signature was created.

A separate clean checkout with a fresh Go module cache and build cache reproduced the SDK results and the complete release using local third-party downloads. The first offline npm install could not write to its cache. A disposable writable copy allowed installation. The first cache check then rejected Go's own 151-byte checkout metadata. Building the API checker with and without VCS metadata isolated its origin. The repeat verified the exact Git hash and rejected any other shared Fons entry. No sparse SDK archive or installation appeared in the fresh shared cache.

## Consequences

The [production controls](2026-12-29-production-release-controls.md) add a rehearsal with separate builder and reviewer roles and a check of measured combinations. They preserve this private release and its existing trust boundaries.

Trust in a reviewed index still requires an independent channel. An origin check needs current trusted signers and revocations. Synthetic keys cannot supply that trust. Public naming, license, key custody, release origins, support limits and wider native qualification remain maintainer decisions or separate evidence. ARM64 stays deferred.
