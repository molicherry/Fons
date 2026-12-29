# F4.1 and F4.2 • Application kits and acceptance

English | [简体中文](f4-apps.zh-CN.md)

The private `0.1.0-rc.1` passed for three amd64 environments on 2026-12-29. Use the [developer guide](f4-tools.md) to start an independent project, the [installation guide](f4-install.md) to maintain it, and [Releasebook](releasebook.md) to exercise a versioned business workflow. Both kits include [quick instructions](f4-quick.md).

## Choose a kit

- **Developer** ships the separate `fons` and `fons-install` programs, a file proxy with the [reviewed Go SDK](f4-freeze.md) and its locked dependencies, Web assets, notices and the pilot sources. Install Go 1.26.0. Customizing the Web editor also requires Node 24. A generated project can live outside the Fons checkout.
- **Runtime** ships `fons-install`, the two Releasebook application ZIPs, notices and instructions. It runs packaged applications with no compiler, SDK cache, Node or database service. The installer supports one trusted local owner, SQLite and an optional Web store. Keep an offline backup before maintenance. Removal retains data and configuration. Rolling back changed data requires explicit reconciliation and preserves the newer generation without merging its writes.

These archives were built from [`ec4fbef`](https://github.com/molicherry/Fons/commit/ec4fbefd1c919e25d5f3a56d214e15f34e85f038). Compare the complete file against a separately trusted SHA-256 before extracting. The archive manifest records the inventory. Neither the digest nor a passing check grants redistribution rights.

| Private ZIP | Bytes | SHA-256 |
| --- | ---: | --- |
| `fons-developer-0.1.0-rc.1-linux-amd64.zip` | 63,375,999 | `a737915601a6b2fdbc048ebfe0822cfbe8abaacd46f22c1a7b00f3175908e554` |
| `fons-runtime-0.1.0-rc.1-linux-amd64.zip` | 10,735,784 | `13c6de5478dc1ea6edece64a80f055bedd594d6de10f99cb43eb347436326309` |
| `fons-developer-0.1.0-rc.1-windows-amd64.zip` | 63,960,917 | `0478a454a71d07a9f2e8efe30a6b8d2089540520508c7e667f8b489fbc237e63` |
| `fons-runtime-0.1.0-rc.1-windows-amd64.zip` | 11,010,146 | `7bb79cd02a262f7b74049d5ae620e304e78794e0047f26e4b4dbcbe3782235a3` |

## Native acceptance

[Run 52459129346](https://github.com/molicherry/Fons/actions/runs/52459129346) uploaded only two reports. The original Actions ZIPs contain `apps.json` and have separate digests in the [index](evidence/f4/amd64-apps-20261229/index.json). Linux kits matched across Debian and Ubuntu. Both Windows kits matched the independent [cross-build](evidence/f4/amd64-apps-20261229/windows-cross.json) byte for byte. Build and test dependencies stay in separate modules. The default Host matched the [previous executable](f4-support.md) on each system.

| Report | System and disk | Browser | Default Host bytes |
| --- | --- | --- | ---: |
| [Debian](evidence/f4/amd64-apps-20261229/debian.json) | 13, Linux 6.18.64, overlay | 154.0.8037.57 | 8,122,633 |
| [Ubuntu](evidence/f4/amd64-apps-20261229/ubuntu.json) | 24.04, Linux 7.0.0-1020-azure, ext4 | 158.0.8127.88 | 8,122,633 |
| [Windows](evidence/f4/amd64-apps-20261229/windows.json) | Server 2022, 10.0.20348, NTFS | 159.0.8154.59 | 7,785,472 |

Each native run extracted both kits and rebuilt the shipped pilot. The [external projects](../tooling/starters.py) reproduced all four archives, exercised command receipts and access controls, verified an edited React view in a real browser and ran a generated `processor/v1` guest through the F2a Host. The harness reused the [earlier A and E coverage](f3-preview.md) for unchanged framework inputs. It rejected ten invalid creation requests including a name collision.

[Maintenance tests](../tooling/lifecycle.py) used an empty `PATH` for deployment, checked nine rejected packages and interrupted five transitions. They verified migration failure, damaged snapshots, a stale selection, a killed launcher with a surviving child, recovery after removal and exact reinstallation. Web activation followed `1 → 2 → 1 → 2`. The [first Windows run](https://github.com/molicherry/Fons/actions/runs/52457116387) found that ordinary directory copies inherited permissions. The installer now creates and checks protected owner and SYSTEM permissions throughout the Web tree. Both the [fix](https://github.com/molicherry/Fons/actions/runs/52457988037) and the final run passed.

## Business trial

[The local trial](evidence/f4/amd64-apps-20261229/trial.json) recorded 12 real Fons workflow runs, 13 completed jobs and 10 artifact references. The [metadata check](evidence/f4/amd64-apps-20261229/metadata-check.json) compared the [observations](../pilots/releasebook/observations.json) with the repository's run and job records and reported artifact identifiers, names and digests. Confirmation means metadata matched. The application cannot approve a release. It has no GitHub credential.

The pilot ran at [`22bd74e`](https://github.com/molicherry/Fons/commit/22bd74e24694de4044f8ccc4a6a958ad6f1e4e7e). Its releasebook revision 2 ZIP matched this Linux candidate. One review preceded the migration and eleven followed it. Restart preserved all 24 receipts and 24 audit events. All 12 records were confirmed with none pending or flagged. The final installer also read the stopped instance and a separately restored copy. The database and local credentials stay outside Git. Native CI used disposable instances with one deliberate flag and 13 events each. These test decisions never entered the pilot.

## Offline review

Start at the checkout **containing the evidence** with full Git history, Git and Python 3.12. Independently confirm the index SHA-256 and assign it to `pin`. This review used `d8e18d9e7695c367a6b52071ec4c92e2e4ebfda1737f2e0710a599a62d1ddb8a`. The first command checks the reports. The second also checks all four private ZIPs and the two original Actions ZIPs. The two optional paths can be supplied independently.

```bash
python3 -B tooling/verify_rc.py --index-sha256 "$pin"
python3 -B tooling/verify_rc.py --index-sha256 "$pin" --private "$packages" --originals "$originals"
```

Set `packages` to a directory containing `linux/` and `windows/`. Each holds its two ZIPs and `candidate.json`. Set `originals` to the directory containing the untouched `ubuntu.zip` and `windows.zip` Actions downloads. The [verifier](../tooling/verify_rc.py) reports which bytes it checked. It rejected a wrong index digest, a changed Actions archive and a changed runtime package. The [offline job](../.github/workflows/f4-qualification.yml) checks the tracked reports and the public refusal without private files.

## Reproduce the candidate

On a measured Linux host, install the Go 1.26.0 toolchain with sources, a C compiler for the reference Host, Node 24, Python 3.12 and Chrome or Chromium. Use a clean checkout. Populate caches before disabling proxy downloads. Keep the clone and the output directory outside the checkout. The Go 1.26.0 module packer requires a real `.git` directory. A linked worktree failed this check. On Windows follow the [native job](../.github/workflows/f4-apps.yml) using Chrome or Edge.

```bash
set -euo pipefail
umask 077
trial=$(mktemp -d)
git clone --no-hardlinks --no-checkout . "$trial/source"
git -C "$trial/source" checkout --detach ec4fbefd1c919e25d5f3a56d214e15f34e85f038
(
  cd "$trial/source"
  export GOWORK=off GOTOOLCHAIN=local GOMAXPROCS=4
  go mod download
  npm ci --prefix web --ignore-scripts --no-audit --no-fund
  npm ci --prefix examples/web/editor --ignore-scripts --no-audit --no-fund
  export GOPROXY=off
  npm run build --prefix web
  npm run build --prefix examples/web/editor
  (cd tooling && go vet ./... && go test -count=1 ./...)
  python3 -B tooling/accept.py --out "$trial/apps.json"
  mkdir "$trial/packages"
  for target in linux windows
  do
    python3 -B tooling/candidate.py --target "$target" --out "$trial/packages/$target"
  done
)
python3 -B tooling/verify_rc.py --index-sha256 "$pin" --private "$trial/packages"
```

Retain the private outputs with their digests. The [production rules](f4-production.md) still block publication. `--require-public` must fail. This review issues no tag, public Go v1, production signature or general operating-system guarantee. ARM64 and physical power-loss recovery remain deferred.

The Debian rerun used cached downloads and the complete clone above. All four ZIPs and both `candidate.json` files matched. In another fresh directory, with only Go on the build path and an empty user module cache, the first-run instructions produced an installable project. Its sample query and receipt survived an installed restart. Both installation sequences and the sample ledger decision ran in disposable instances.
