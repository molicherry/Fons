# F0 prototype execution and evidence

English | [简体中文](f0-prototypes.zh-CN.md)

The disposable experiments under `prototypes/f0` implement [F0-E01–E04](acceptance-spec.md#15-f0-risk-experiment-deliverables). They are test fixtures, not a production framework or published SDK. The specification is unchanged.

| Experiment | Executable evidence | Remaining boundary |
| --- | --- | --- |
| F0-E01 | Two helper processes, separate PG lock/business connections, server-observed waits, old-epoch facts/receipts, timeout/disconnection/serialization | One locked PG combination, not every source |
| F0-E02 | Real Go guest, strict imports, data/memory/authorization/budgets, four cancellation variants/reclamation, native/single/three-stage costs | Prototype budgets; SDK/platform qualification is separate |
| F0-E03 | Independent builds, complete module/chunk graph, verified bytes before sending, real L1/L2 commands/refresh/late responses | Controlled Node fixture, not the production Go Host |
| F0-E04 | SQLite backup, Wasm/import/cancel, local channel and publication probes | Native Windows arm64 evidence remains required |

## Prerequisites

Use [candidates.json](../prototypes/f0/candidates.json): Go 1.26.0, Node 24.19.0, pnpm 11.25.0, PostgreSQL 16.14, Python 3.12, jsonschema 4.26.0. Go/pnpm locks pin dependency resolution. Candidate minimum OS values are not qualified merely by being selected. O02's distribution-license decision and complete transitive-license inventory remain open.

```sh
python3 -m venv /tmp/fons-f0-python
. /tmp/fons-f0-python/bin/activate
python3 -m pip install -r prototypes/f0/requirements.txt
cd prototypes/f0/p3-react
pnpm install --frozen-lockfile
pnpm exec playwright-core install chromium
cd ../../..
docker run -d --rm --name fons-f0-pg \
  -e POSTGRES_PASSWORD=f0proto -e POSTGRES_DB=fons \
  -p 127.0.0.1:55432:5432 \
  postgres:16.14@sha256:95206741a5b214807675e14165369d05b93a9cf692223b616d07cca227e74b0b
export F0_PG_DSN='postgres://postgres:f0proto@127.0.0.1:55432/fons?sslmode=disable'
```

Playwright needs its documented OS libraries; `install --with-deps chromium` installs them on supported Linux runners. `CHROME_BIN` or `PLAYWRIGHT_CHROMIUM_EXECUTABLE` selects an existing browser; the report records its actual version. Node is a prototype development dependency.

P1 creates/removes a random private schema and lock key. P2 observes a real PostgreSQL wait in `pg_stat_activity` before cancelling the import. Timer-only unit fixtures cannot satisfy that database case.

## Run and verify

At the repository root, choose a fresh output directory:

```sh
python3 prototypes/f0/run-evidence.py --out /tmp/fons-f0-run-1 --require-linux
# Equivalent npm entry:
npm run verify:f0 -- --out /tmp/fons-f0-run-2 --require-linux
python3 prototypes/f0/coverage.py --dir /tmp/fons-f0-run-1 --require-linux
```

For automatic output allocation, `npm run verify:f0 -- --require-linux` retains a fresh system temporary directory and prints its path. Bare `npm run verify:f0` selects the global gate, so it exits 2 when native Windows acceptance is blocked even if every Linux experiment passes. A new temporary run does not rewrite the retained-run index.

`--go /path/to/go` or `FONS_GO` selects the Go 1.26.0 compiler; the runner sets `GOTOOLCHAIN=local` and will not upgrade Go 1.25 automatically. `--dsn` selects another disposable PG, and `--timeout` a per-command deadline. Explicit nonempty output is refused so a rerun cannot reuse old success.

Omitting coverage `--dir` follows `evidence/index.json` and its `current_linux_run`, never the historical top-level reports. A missing, malformed or escaping index is an error; explicit `--dir` bypasses it.

The runner builds the actual guest, runs Go/evidence regressions, PG/Wasm/Linux probes, positive and negative envelope validation, locked UI build, Node tests, real Chromium integration, and a Windows arm64 cross-build. Cross-compilation is build evidence only.

Keep the complete run directory:

- `run.json`: commands, exit codes, timestamps, environment/tool versions, base/head SHA, executable-source/specification/lock identities, artifact digests.
- `coverage.json`: explicit required-case coverage, separate Linux/native/global results.
- `p1-ownership.json`, `p2-processor.json`, `p2-schema.json`, `p3-react.json`, `p4-windows-arm64-linux.json`: original experiment outcomes.
- `logs/`, `p2-envelopes/`, `bin/`: raw logs, protocol fixtures and compiled probes.

`acceptance-cases.json` registers required cases. Missing/failed/blocked evidence is never promoted. In every mode, exit 0 means the selected gate passed, 1 means failure, and 2 means blocked/not-run. The default selects the global verdict; `--require-linux` explicitly selects Linux, and `--require-native` requires Linux plus a guarded original Windows arm64 report. Linux can pass while the global result stays blocked.

Source identity includes new working-tree code, manifests, locks and normative contracts, excluding generated output and nonnormative outcome/usage Markdown. Recording results does not rewrite measured code. Code/specification/lock or retained artifact changes invalidate verification. Hashes detect accidental substitution; they are not signatures.

Top-level old JSON under `prototypes/f0/evidence` is historical, not current acceptance. The evidence index identifies a retained current run. Complete CI artifacts include binaries ignored by Git; keep that bundle to recheck its digests.

## Native Windows arm64

Use native arm64 PowerShell and a native arm64 Go compiler:

```powershell
pwsh -File prototypes/f0/p4-windows-arm64/verify.ps1 -Out C:\f0-evidence\p4-windows-arm64.json -CandidateMinimumOS "Windows 11 arm64 (build 22000)" -CandidateMinimumBuild 22000
```

The script builds its guest, restores GOOS/GOARCH on every exit, records OS/process/compiler guards and lock identities, and probes named pipes/publication. Non-native execution exits 2. Local API success does not close an explicitly blocked publication-durability result. Combine an original native report with a fresh Linux run using `--native-report /path/to/p4-windows-arm64.json --require-native`. A trusted native runner is still necessary.

## Regression and CI

During ARM64 deferral CI passes `--amd64-only --require-linux` to both `run-evidence.py` and `coverage.py`. This scope uses a distinct registry digest. It keeps all Linux cases, requires the local probe to report `linux/amd64`, omits the Windows ARM64 cross-build and leaves F0-E04 blocked. The commands above without that option retain the original scope.

```sh
npm run test:f0-evidence
cd prototypes/f0
go test -count=1 ./...
cd p3-react
pnpm test
```

`FONS_F0_PG_DSN` enables real PG Go integration; the runner sets it together with `F0_PG_DSN`. Missing browser/database prerequisites cannot count as acceptance success. On GitHub Actions the F0 acceptance step uses the runner-assigned port for the PostgreSQL service. The local example retains `55432`. The [F0 workflow](../.github/workflows/f0-prototypes.yml) runs available Linux checks and retains original evidence on failure. It does not provision Windows arm64, choose licensing, set merge rules, or establish F3/F4 support. Remove the disposable database with `docker rm -f fons-f0-pg`.
