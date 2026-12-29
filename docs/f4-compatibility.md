# SDK compatibility review for the Go preview

English | [简体中文](f4-compatibility.zh-CN.md)

The [Linux amd64](evidence/f4/amd64-preview-20261229/linux-sdk.json) and [Windows Server 2022 amd64](evidence/f4/amd64-preview-20261229/windows-sdk.json) checks passed for `fea5bee` with Go 1.26.0. This qualifies the named preview pairs for [private staging](f4-release.md). The public Go API remains a preview. The [machine policy](../tests/f4/sdk-policy.json) disables a public freeze and publication.

The subsequent [freeze decision](f4-freeze.md) pins the common source surface and checks the full Go module at `9b3845b`. This page retains the earlier private export results.

## What changed

The [compatibility check](../tests/f4/compatibility.py) reads compiler export data through three independent Go modules. The public packages are `fons.dev/fons/sdk/go` and `fons.dev/fons/sdk/host`. The former uses the standard library only. The application owns its tables, authentication adapter, resource lifetimes and migrations. The [embedding guide](go-preview.md) describes required callbacks and failure recovery.

| SDK source | Protocol | Compiled result |
| --- | --- | --- |
| `4eb3179` | `go/preview.1` | 57 contract entries and 20 assembly entries |
| `68dabfc` | `go/preview.2` | One changed constant, `fons.SDK`. The same 20 assembly entries and 19 additions with `fons_web` |
| `fea5bee` | `go/preview.2` | Matches the preceding second preview byte for byte in both API inventories. The SDK archive and application executable have new digests |

An inventory entry can be a package name, type, field, method, function or constant. The checker preserves field order, embedding, tags, comparability and parameter names. Any further change requires review. API identity alone cannot validate owner SQL, admission, cancellation or receipts. Keep the [E01–E08 evidence](f3-preview.md#external-app), the original A references and the new native observations with the [release index](evidence/f4/amd64-preview-20261229/index.json).

## Tested application combinations

In each two-digit ID, the first digit is the notebook revision and the second is the SDK preview. Preview 2 in this table uses `fea5bee`. `3p` retains both the application and SDK export of `68dabfc`. The nine combinations use the [locked independent client](../examples/notebook/go.mod) with its development replacement removed. All headless programs compiled.

| Pair | Observed behavior |
| --- | --- |
| `11` | Revision 1 initializes the original slot and can reopen its own retained copy |
| `12` | Earlier application source builds with SDK 2, writes and reopens |
| `21`, `31`, `41` | SDK 1 refuses all three callers requiring protocol 2 with `UNSUPPORTED_VERSION` before creating a store |
| `22` | Revision 2 upgrades a copy of `11` with an appended owner migration |
| `3p` | Revision 3 upgrades a copy of `22` and drops the redundant index |
| `32` | Rebuilding revision 3 with the candidate SDK works on a fresh slot and after restart. It cannot replace the selected `3p` executable at the same revision |
| `42` | Packaged revision 4 advances a copy of `3p` without DDL. The optional Web profile also rebuilds |

For `41` the Web build specifically fails on missing `host.WebOptions` and `host.OpenWeb`. A network error or a missing toolchain cannot satisfy this check. The previous Windows diagnostic also built revision 3 using a local replacement. The [native handoff](evidence/f4/amd64-preview-20261229/windows.json) separately checked that executable. Always select by executable digest. Keep the old binary, data and applicable Web assets together.

## Run the checks

Use a clean checkout with full history, Python 3.12, Go 1.26.0 and trusted locked downloads from `go mod download`. Run from the repository root. On Windows use `python` in place of `python3` and a fresh file under a private directory for `--out`. The Python command also runs the compiler and Host tests with default and Web tags. It needs Git history and the pinned F3 evidence. The standalone compiler comparison can run during development.

```bash
npm run verify:f4:api
npm run test:f4
trial=$(mktemp -d)
python3 -B scripts/verify-f4-sdk.py --out "$trial/sdk.json"
```

## Before changing a lock

1. Compare `go run ./tests/f4/api -print` to the [reviewed inventory](../tests/f4/go-preview.json). Review interface additions against implementations supplied by callers. Check struct literals, defaults, JSON tags, constants, cancellation, permissions, deadlines and retry behavior. A new optional API must leave both shared packages usable by old clients.

2. Preserve earlier SDK and executable pins. A breaking contract needs an explicit new version, an adaptation or migration procedure and tests for rejection before side effects. Rerun the independent clients, upgrade, rollback and native tests for the affected inputs before accepting a replacement inventory. Keep the unmodified historical evidence.

3. Check [processor/v1](processor-v1.md) and [Web v1](web-v1.md) separately. The reviewed A06 records use the same guest digest with 18 accepted and 15 rejected documents on both platforms. A08 matches the three locked Web artifacts and four SDK cases. These scopes do not extend to new engines, browsers, public guest packaging or ARM64.

4. Before public freeze, decide the official module path, naming, license, supported toolchains and OS versions, deprecation period, supported upgrades and distribution trust. Test the actual publishable Go module using those terms and new checksums. Keep the sparse file-proxy export isolated from normal module caches. A root build can record the checkout's own Git revision in a Go `.info` file. A sparse module ZIP, extracted module directory or private module lock in the shared cache is a failure.
