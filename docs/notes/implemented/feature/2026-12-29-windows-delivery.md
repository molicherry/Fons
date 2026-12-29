# Agent Note: Rehearse private Windows amd64 delivery

Status: implemented

English | [简体中文](2026-12-29-windows-delivery.zh-CN.md)

## Problem

[The first private bundle](../../implemented/feature/2026-12-27-local-candidate.md) covers Linux. The native Windows Server 2022 smoke run at `fea5bee` checked two application profiles but left unpacking, independent rebuilding, the earlier callers and rollback untested on Windows. Keep AR01, AR02, AR06, AR08–AR10 and AR12.

## Decision

Build from the exact reviewed F3 revision and check its pinned two-platform index. Keep the tooling revision separate. Reuse the local format, public API inventory, private SDK proxy, template and notice hashes. Select the two Windows executables explicitly, include PowerShell instructions in both languages and compare the default CLI and both consumer profiles to the Windows record. Use the measured build flags. Add no runtime dependencies or services.

Use the original E01 and E08 drivers on a native Windows runner. Make the pipe reader work with Windows handles. Require the packaged revision 4 in the migration and receipt checks. Keep the repository, runner output and private distribution separate. Upload only bounded verification metadata. Independently reproduce the candidate bytes on Linux and join their digest to the native result before handoff.

## Alternatives considered

A cross-build can compare bytes but cannot exercise the Windows process or SQLite handoff. Uploading the ZIP on a public run would also distribute a private sparse Go export. Remeasuring unrelated load for a changed packaging tool would assign a new version to the template without a product change.

## Verification

Reject mismatched indexes, SDK, locks, executables, names, ZIP types and notices before extraction. Preserve Linux bundle compatibility. Stage twice, extract to a fresh path with spaces and rebuild without network access or a module replacement. Verify prior binary pins, interrupted selections, invalid pairs, receipt replay after retention, clean shutdown and rollback on preserved copies. Run the packaged instructions. Scope any native result to the measured OS and source.

[Run 52425149411](https://github.com/molicherry/Fons/actions/runs/52425149411) at `49f4d43` passed on Windows Server 2022 build 20348. The [native record](../../../evidence/f4/amd64-preview-20261229/windows.json) and [independent Linux reproduction](../../../evidence/f4/amd64-preview-20261229/windows-cross.json) agree on 17,825,859 package bytes, both current consumer profiles and all nine application and SDK pairs. The CLI kept its 168 dependencies, 7,785,472 bytes and F3 digest. The PowerShell commands in the two guides matched and ran successfully from a path with spaces.

All four template tests passed in each profile. E08 resumed three interrupted selections and reopened each preserved rollback pair. The separate handoff also rebuilt the historical Windows diagnostic with its local replacement, checked its distinct digest and replayed its batch through the package and fresh template. Neither old program substitutes for the other. Only the successful JSON records left the runner through the F4 artifact.

## Consequences

The dependency cache, digest channel and destination parent must be trusted. External effects and post-cutover writes require separate reconciliation. Keep ARM64 deferred. Minimum OS coverage, signing, license, public SDK stability and public distribution remain open.

## First native run

[Run 52424150062](https://github.com/molicherry/Fons/actions/runs/52424150062) at `d180c1a` reached the original E08 driver after rebuilding the templates and running their tests. The new caller omitted the parent directory for the disposable slots. It failed before the first database opened. Create the private area explicitly, as the F3 caller does. A Linux run of this handoff with the packaged executable reproduced the original three interrupted upgrades, eight refused transitions and three preserved-copy rollbacks. The failed run supplies no Windows qualification.
