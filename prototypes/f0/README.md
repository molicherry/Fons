# F0 risk prototypes

English | [简体中文](../../docs/f0-prototypes.zh-CN.md)

Disposable experiments for F0-E01–E04. See the bilingual [execution and evidence guide](../../docs/f0-prototypes.md) for prerequisites, commands, exact scope, and remaining blockers.

Run `python3 prototypes/f0/run-evidence.py --out /tmp/fons-f0-run-1 --require-linux` from the repository root after installing the documented prerequisites. Each run needs a fresh output directory. Linux success is separate from native Windows arm64 acceptance; F0 stays blocked until required native evidence exists.

Top-level files under `evidence/` are historical measurements. `evidence/index.json` identifies a retained current run. Preserve the complete run/CI artifact when rechecking source and artifact hashes.
