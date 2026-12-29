# Agent Note: Prepare SDK compatibility review before a freeze

Status: implemented

English | [简体中文](2026-12-29-sdk-compatibility.zh-CN.md)

## Problem

The [Go preview](../../../go-preview.md) records today's compiled API. Reviewing only a regenerated list could miss a break for earlier callers, a different sparse module at the same pseudo-version, or drift from the separately reviewed Web and processor profiles. F4 needs a repeatable comparison and explicit limits before maintainers can decide on a public SDK. Preserve AR02, AR05, AR06, AR09, AR10 and AR12.

## Decision

Compare actual default and Web exports for the two Go preview protocols and the previously measured second preview. Permit only the recorded SDK constant transition and the opt-in Web additions. Bind decisions to the independent application builds, their SDK and source locks, the preview acceptance matrix and both native dependency boundaries. Check the original Web v1 and processor/v1 locks against A06 and A08. Reuse E01, E04, E07 and E08 and their prior A references. Add tests only for gaps in the evidence.

## Alternatives considered

A version string alone cannot establish callback or struct compatibility. Treating every code-only change as a schema change would discard the code-only upgrade case. A new public Go module or extra runtime registry would change the distribution and default dependency boundaries before review.

## Verification

Rebuild and verify historical and candidate API surfaces from the pinned exports. Detect changed methods, fields, tags, constants, added capabilities and incompatible or incomplete results. Join the client and native records by exact version and digest. Verify ordinary applications still use only the public Go entry points, with optional profiles excluded from the default CLI. Distinguish preview coverage, existing scoped freezes, untested targets and public release blockers.

The [Linux](../../../evidence/f4/amd64-preview-20261229/linux-sdk.json) and [Windows](../../../evidence/f4/amd64-preview-20261229/windows-sdk.json) checks at `49f4d43` passed. They read three real client exports. The 57 contract entries differed only in the SDK constant across protocols. All 20 common assembly entries matched. The second preview added 19 optional Web entries. Its earlier and current API inventories matched byte for byte.

Pair 32 could initialize and reopen a new slot while E08 refused replacement at the same revision. With SDK 1, the application 4 headless binary built and refused startup. Its Web build specifically lacked `host.WebOptions` and `host.OpenWeb`. Both platforms matched the same Web artifacts, SDK cases, guest binary and positive and negative processor vectors. The [policy](../../../../tests/f4/sdk-policy.json) leaves public freeze disabled. The tests rejected changed surfaces, silent admission and plugin scope changes.

## Consequences

The [full module review](2026-12-29-go-freeze-review.md) later froze the exact measured preview contract. The earlier compatibility pairs retain their original scope.

A compiler inventory cannot prove behavioral compatibility. The evidence covers selected applications, pinned toolchains and environments only. Keep the public Go SDK unfrozen and ARM64 deferred. Existing processor and Web scopes remain unchanged.
