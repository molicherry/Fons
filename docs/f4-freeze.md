# Go SDK freeze decision

English | [简体中文](f4-freeze.zh-CN.md)

The rebuild commands below target the retained review inputs at `40d5627`. Follow the [F4.3 procedure](f4-3.md) for separate checkouts of the current branch and the retained packages.

**2026-12-29, F4.** The engineering review accepts the exact Go source contract of `go/preview.2` for a trusted application with one local SQLite slot per Host on the [measured amd64 systems](f4-support.md). Public Go v1 is **withheld**. The existing private deliveries remain previews. This decision changes no protocol constants, module imports, database formats or driver choices.

## What is frozen

| Surface | Reviewed guarantee | Change that needs a new review |
| --- | --- | --- |
| `fons.dev/fons/sdk/go` | 57 compiler inventory entries. Contracts depend on the standard library only. Preserve error fields, result JSON tags, owner callback types and method sets. | Fields, order, tags, comparability, interface methods, values or the SDK identifier |
| `fons.dev/fons/sdk/host` | 20 entries. `Open` accepts `go/preview.1` and `go/preview.2`. An unsupported SDK fails before storage acquisition. | Registration, startup, cleanup, cancellation, trust or storage ownership semantics |
| `fons_web` | 19 additional entries. `OpenWeb` requires `go/preview.2`, one selected loopback slot and the matching activation revision. The caller owns the listener and login. | Changing shared exports, accepting older callers, or silently starting Web resources |
| Plugins | Keep [processor/v1](processor-v1.md) and [Web SDK 1.0.0](web-v1.md) in their existing profiles. | Any new engine, runtime artifact, browser or target combination |

The [compiled inventory](../tests/f4/go-preview.json) counts declarations and fields as well as package names. The [policy](../tests/qualification/freeze.json) pins SHA-256 `46ffe40e0ac91d2aff8d6d56084f47063212c6c5b5b98f4d192d19b4d3e64bb2`. The review covers source compatibility when compiled with Go 1.26.0. It makes no promise of a native shared-library ABI. There is no supported access to internal packages, raw control tables or a generic multi-database Host.

The [embedding contract](go-preview.md) governs ownership, scoped SQL and retry semantics. A trusted adapter authenticates each call. Authorization applies again at commit and before returning results, including replay. Stop admission when a required worker fails. A close timeout ends a caller's wait while actual cleanup retains the slot. After an uncertain write, reopen the same slot and look up its original receipt before retrying under the original identity. Apply [A03, A06, A08 and E01–E08](acceptance-spec.md#external) using the [existing evidence](f3-preview.md#external-app) for unchanged product bytes.

## Module and program identity

| Git input | Archive bytes | Expanded bytes | Go module sum |
| --- | ---: | ---: | --- |
| [`fea5bee` private subset](evidence/f4/amd64-preview-20261229/linux.json) | 2,139,598 | 2,066,524 | `h1:emAzUfQ/0sM5sBLV4AZ1Qf+PxHrgRcdszYXWYRqlK1k=` |
| `fea5bee` full root | 70,122,818 | 201,217,375 | `h1:2CqjYXRP1kL/4XR3SKasJV9zbfH+8aK8xyw4ej1IcF4=` |
| [`9b3845b`](https://github.com/molicherry/Fons/commit/9b3845b410348bfcbab241ab9efb6b8b04b43d00) full root | 2,406,342 | 5,991,259 | `h1:GNLntCNgCOH/CLHtM7RxlgZGA4YfnxvSf9ygGLTp2vU=` |

The first two archives share a pseudo-version and `go.mod`. Each fails Go's checksum check with the other's lock. Keep the old preview cache isolated. Preserve its exact archive for rollback. Never edit existing sums to force an install. Go's content hash and a ZIP byte digest serve different purposes.

The [evidence directory](evidence/go.mod) has a package-free module boundary. This keeps 195,440,495 historical bytes from the old tree and subsequent observations out of ordinary client downloads. The reports remain in Git. The new root module uses `v0.0.0-20261229033017-9b3845b41034` and the same product sources as `fea5bee`. The review uses the module ZIP code shipped with the pinned Go compiler and checks the complete eligible Git file list. Use a new reviewed version for any changed archive.

## Admission and rollback

The [nine preview pairs](f4-compatibility.md) remain applicable to the original exports. The new full module separately built the original revision 1 client and current revision 4 with no workspace or replacement. Both ran in fresh slots. Each native environment passed five headless and six Web-tagged tests. The Web-tagged suite includes rejection of a protocol 1 caller before storage access. It does not imply a new browser qualification.

Both full-module rebuilds of revision 4 were refused on copies of a selected private revision 4, including when given the exact old digest. A test-only edit advanced the application to 5 on a copy, with no new DDL. It replayed one old receipt, accepted one isolated write, reopened and refused the previous binary. Reopening a preserved copy with the old executable yielded only the original receipt. Never roll a live database backwards. Reconcile writes accepted after cutover before reverting. The template shipped here still declares revision 4.

## Change and retirement policy

Keep protocol 1 headless admission throughout this reviewed line. Review even additive changes against the previous compiled inventory and exact client locks. A new required interface method, field reorder or different default behavior needs an explicit compatibility decision. Introduce a distinct protocol for incompatible behavior, document the old and new call sequence, provide a migration or adapter, keep the previous verified release available, and prove both refusal before side effects and rollback. Grants do not expand during upgrade.

Before public v1, maintainers must settle the module origin and name, distribution rights, supported release window and signing authority. For proposed stable releases, announce any deprecation with a replacement, last supported version and removal boundary. Preserve an old path for at least one subsequent supported release and remove only at a reviewed breaking boundary. Emergency withdrawal requires explicit impact and recovery instructions. Test the exact publishable version, final locks, migration and [production controls](f4-production.md) again. No stable support dates are implied by this review.

## Repeat the checks

Use a clean checkout with full history, Python 3.12, Git, Go 1.26.0 and a C compiler. Populate the third-party cache with `go mod download` first. Linux also needs `findmnt` and `readelf`. On Windows use Python and a new path in a private fixed NTFS directory. See the [native workflow](../.github/workflows/f4-review.yml).

```bash
set -euo pipefail
umask 077
trial=$(mktemp -d)
npm run verify:f4:api
npm run test:f4
npm run test:f4:review
python3 -B tests/qualification/native.py --out "$trial/native.json"
```

On the measured Debian host, set `pin` to the independently verified [review index](f4-production.md) digest, and `pair` to the original five-file private directory. The first command prepares the [source kit](f4-sdk-kit.md). Verification regenerates the kit and compares every byte before trying a clean build. Both paths exercise the template with local dependency caches.

```bash
python3 -B tests/qualification/kit.py --index-sha256 "$pin" --private "$pair" --out "$trial/sdk.zip"
python3 -B tests/qualification/kit.py --index-sha256 "$pin" --private "$pair" --verify "$trial/sdk.zip"
```

The reviewed `fons-9b3845b-go-review.zip` is 2,712,746 bytes. Its SHA-256 is `4dcf737b55dcbd77c007f4528bc8aa9708a37c966732c35d76c2665139d53bf5`. This digest covers the entire private kit, including the template and notices. Obtain it through an independently trusted channel before extracting a received copy.
