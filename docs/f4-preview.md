# Local Go preview delivery

English | [简体中文](f4-preview.zh-CN.md)

The private `go/preview.2` packages for Linux amd64 and Windows Server 2022 amd64 passed native checks on the [F3 product revision](f3-preview.md). Use [paired release verification](f4-release.md) to inspect or recover the exact ZIPs. The [SDK review](f4-compatibility.md) records the earlier callers and the boundaries of this preview. No public feed, signature, tag or distribution license is included.

## Check the public API

With Go 1.26.0 and the locked modules available locally, run from the repository root.

```sh
npm run verify:f4:api
go test -count=1 ./tests/f4/api
```

The [checker](../tests/f4/api/main.go) reads compiler export data for `sdk/go` and `sdk/host`, first with default tags and then with `fons_web`. The [inventory](../tests/f4/go-preview.json) records package and symbol names, constants, signatures, field order, tags, struct comparability and the Web additions. The tool intentionally records parameter names for review. Print a candidate with `go run ./tests/f4/api -print`. Examine any change with the SDK version, migration policy and external builds before accepting an inventory update. The check alone cannot prove source or behavioral compatibility. The native suites run it on Linux amd64 and Windows Server 2022 amd64.

## Reproduce the original Linux rehearsal

Run this Linux-only command in a clean `fea5bee` checkout with full history, Python 3.12, the pinned validators and the same Linux Go download cache as [F3](f3-acceptance.md#application-run). Rebuild the pinned Web assets and install the locked modules as described in [the notice procedure](third-party.md). Set `evidence` to the absolute path of the corresponding two-system F3 evidence directory. It must include the API results on both systems and the independent application measurements. The older `68dabfc` archive supplies the comparison, so it cannot serve as the candidate itself.

```bash
set -eu
umask 077
trial=$(mktemp -d)
npm run verify:f4 -- --evidence "$evidence" --out "$trial/rehearsal"
```

The [builder](../scripts/verify-f4.py) checks the existing A and E reports and compares both Go API profiles with `68dabfc`. It regenerates the reviewed notices and uses the E01 file proxy to create an independent template. Two separate directories must produce identical ZIP bytes. Then an empty module cache and build cache must reproduce the measured headless and Web programs, including imports and module sums, without changing the template locks. The packaged notebook upgrades an isolated copy made by the archived revision 3 executable. It replays the earlier batch and writes a new entry. The rebuilt notebook must reopen the slot, retrieve the earlier receipt and read all three entries. The retained database must be byte-identical to the original. E08 supplies the earlier binary digests and the migration and rollback observations.

The output contains `candidate.zip` and `report.json`. Keep them private. Obtain the expected SHA-256 via a trusted channel independent of the package. Set `pin` to that 64-character digest. The [inspector](../tests/f4/delivery.py) needs only Python's standard library and never executes the archive. Omit `--extract` for read-only inspection.

```bash
python3 -B tests/f4/delivery.py "$trial/rehearsal/candidate.zip" \
  --sha256 "$pin" --extract "$trial/unpacked"
```

See the [included guide](f4-guide.md) for offline use and rollback. The template has no `replace` directive. The sparse SDK export shares a pseudo-version with the tested source commit and must stay in a private cache. Third-party downloads remain separate. The bundle includes the default CLI, headless notebook, both guides, SDK proxy, template, API inventory, notices and manifest. The optional Web executable is rebuilt for comparison only.

## Scope and remaining decisions

| Target | Evidence used | Open items |
| --- | --- | --- |
| Linux amd64 | F3 native checks, two API profiles, candidate rebuild and handoff | Deployment OS range, storage faults on physical devices |
| Windows Server 2022 amd64 | Two native package builds, offline consumer, CLI and PowerShell, both SDK probes, three interrupted selections and rollbacks | Other Windows versions and deployment-specific environments |
| Linux and Windows ARM64 | Deferred | Native testing and packaging |
| Public delivery | Local verification only | Distribution license, naming, provenance, signing and revocation, supported release matrix |

## Measured Linux rehearsal

Use the checkout containing the [F3 results](f3-preview.md) for the evidence and a clean worktree of [`fea5bee`](https://github.com/molicherry/Fons/commit/fea5beefe74e776785cc2a55e5d4ebfd50d0ceec) for the build. The two directories must be separate. Point `evidence` at `docs/evidence/f3/amd64-preview-20261227` in the results checkout. Prepare the locked Web assets in the build worktree before running the staging command above.

The compiler checks recorded 57 entries for the Go contracts, 20 for assembly and 19 additions for Web in the [preview API](../tests/f4/go-preview.json). Both amd64 platforms matched. Two Linux builds produced identical 18,171,829-byte ZIP files with 41 distinct notice texts. Both language versions of the [guide](f4-guide.md) ran in paths containing spaces. The headless and Web rebuilds matched the [E01 digests](evidence/f3/amd64-preview-20261227/linux/application.json).

The packaged notebook upgraded a copy created by the deployed revision 3 binary. The old two-entry batch replayed exactly, a new entry committed, and a fresh template build reopened all three records and two receipts. The retained copy was unchanged. Interrupted upgrades, incompatible inputs and rollback use the [E08 observations](f3-preview.md#external-app). The local ZIP and its report remain outside the repository.

| Input | Verified value |
| --- | --- |
| SDK version | `v0.0.0-20261227180419-fea5beefe74e` |
| SDK ZIP SHA-256 | `aa6a7d096dacb2490302341a5f1c89829df8b8291c9856319d10cdb5102e4632` |
| API SHA-256 | `46ffe40e0ac91d2aff8d6d56084f47063212c6c5b5b98f4d192d19b4d3e64bb2` |
| Evidence index SHA-256 | `662dcd39305ef5c835f9dd429e119f18a3c5032b0178a1f80884671e5b3676dc` |

## Windows rehearsal

[Run 52425149411](https://github.com/molicherry/Fons/actions/runs/52425149411) passed on Windows Server 2022. Both native builds and the independent cross-build produced 17,825,859 identical bytes. The Windows CLI kept 168 packages and 7,785,472 bytes. Both profiles passed the four independent tests. See the [native results](evidence/f4/amd64-preview-20261229/windows.json) and the [initial test-directory failure](notes/implemented/feature/2026-12-29-windows-delivery.md#first-native-run).

Use a separate clean tooling checkout with full history. The [Windows builder](../scripts/verify-f4-windows.py) requires the product inputs from `fea5bee`, the exact [two-platform evidence index](evidence/f3/amd64-preview-20261227/index.json), Go 1.26.0, Python 3.12 and Node 24. Run `go mod download` and `npm ci --prefix web --ignore-scripts --no-audit --no-fund` first. Only these preparation steps need a registry. Use a trusted private output parent outside the repository.

On Windows Server 2022 amd64 use PowerShell 7.4 or later. The native check executes the packaged programs and the shared commands in [both guides](f4-windows-guide.md). Supply a fresh destination. The workflow keeps the archive on the ephemeral runner and uploads only the successful report.

```powershell
python -B scripts/verify-f4-windows.py --out "$env:TEMP\f4-windows"
```

On Linux amd64, reproduce the Windows package with the same prerequisites. Compare the archive SHA-256, sizes, executable matrix and release metadata with the independent Windows report. The cross-build never executes Windows binaries. Before extracting, obtain the trusted digest separately.

```bash
trial=$(mktemp -d)
python3 -B scripts/verify-f4-windows.py --cross --out "$trial/windows"
python3 -B tests/f4/delivery.py "$trial/windows/candidate.zip" --target windows/amd64 \
  --sha256 "$pin" --extract "$trial/install"
```
