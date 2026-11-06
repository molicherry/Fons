# F0 risk prototypes

English | [简体中文](../../docs/f0-prototypes.zh-CN.md)

Disposable experiments for F0-E01–E04. See the bilingual [execution and evidence guide](../../docs/f0-prototypes.md) for prerequisites, commands, exact scope, and remaining blockers.

Required candidate tools: **Go 1.26.0**, Node 24.19.0, pnpm 11.25.0, Python 3.12 and jsonschema 4.26.0; PostgreSQL 16.14 and the locked Playwright browser are needed for full execution. The runner sets `GOTOOLCHAIN=local`, so a system Go 1.25 compiler will not auto-upgrade.

From the repository root, run `npm run verify:f0 -- --require-linux` after installing these prerequisites. If Go is outside PATH, use `python3 prototypes/f0/run-evidence.py --go /absolute/path/to/go --require-linux` or set `FONS_GO`.

Omitting `--out` creates, prints and retains a fresh system temporary directory. An explicit `--out /tmp/fons-f0-run-1` must be new or empty. Neither form overwrites retained evidence or changes its index.

`python3 prototypes/f0/coverage.py` follows `evidence/index.json`; `--dir` explicitly selects another run. Exit codes always mean 0=passed, 1=failed, 2=blocked/not-run for the selected gate. The default gate is global; only `--require-linux` selects Linux alone. Linux success is separate from native Windows arm64 acceptance.

Top-level files under `evidence/` are historical measurements. `evidence/index.json` identifies a retained current run. Preserve the complete run/CI artifact when rechecking source and artifact hashes.
