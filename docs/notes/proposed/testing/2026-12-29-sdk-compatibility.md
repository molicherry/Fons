# Agent Note: Prepare SDK compatibility review before a freeze

Status: proposed

English | [简体中文](2026-12-29-sdk-compatibility.zh-CN.md)

## Problem

The [Go preview](../../../go-preview.md) records today's compiled API. Reviewing only a regenerated list could miss a break for earlier callers, a different sparse module at the same pseudo-version, or drift from the separately reviewed Web and processor profiles. F4 needs a repeatable comparison and explicit limits before maintainers can decide on a public SDK. Preserve AR02, AR05, AR06, AR09, AR10 and AR12.

## Proposal

Compare actual default and Web exports for the two Go preview protocols and the previously measured second preview. Permit only the recorded SDK constant transition and the opt-in Web additions. Bind decisions to the independent application builds, their SDK and source locks, the preview acceptance matrix and both native dependency boundaries. Check the original Web v1 and processor/v1 locks against A06 and A08. Reuse E01, E04, E07 and E08 and their prior A references. Add tests only for gaps in the evidence.

## Alternatives considered

A version string alone cannot establish callback or struct compatibility. Treating every code-only change as a schema change would discard the code-only upgrade case. A new public Go module or extra runtime registry would change the distribution and default dependency boundaries before review.

## Acceptance criteria

Rebuild and verify historical and candidate API surfaces from the pinned exports. Detect changed methods, fields, tags, constants, added capabilities and incompatible or incomplete results. Join the client and native records by exact version and digest. Verify ordinary applications still use only the public Go entry points, with optional profiles excluded from the default CLI. Distinguish preview coverage, existing scoped freezes, untested targets and public release blockers.

## Risks

A compiler inventory cannot prove behavioral compatibility. The evidence covers selected applications, pinned toolchains and environments only. Keep the public Go SDK unfrozen and ARM64 deferred. Existing processor and Web scopes remain unchanged.
