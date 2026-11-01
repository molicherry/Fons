# F0 risk prototypes

Throwaway prototypes for the F0 experiments in
[docs/implementation-plan.zh-CN.md](../../docs/implementation-plan.zh-CN.md).
Nothing here is a published SDK, and no result here makes the framework
runnable.

| Experiment | Status | Evidence |
| --- | --- | --- |
| P1 PostgreSQL ownership, instance lock, epoch ordering | passed | `evidence/p1-ownership.json` |
| P2 processor/v1 envelope and `fons_query_v1` imports | passed | `evidence/p2-processor.json`, `evidence/p2-schema.json` |
| P3 React shared runtime for independently built plugins | passed | `evidence/p3-react.json` |
| P4 Windows arm64 native execution | blocked | `evidence/p4-windows-arm64.json` |

The first revision of P2 used a self-invented envelope and a single
`count_rows` import; it was discarded. P2 now emits the documented
`processor/v1` request/response and calls all four `fons_query_v1` imports.
Envelopes are validated against `docs/contracts/processor-v1.schema.json`
with `jsonschema` (see `evidence/p2-schema.json`).

## Toolchain actually used

| Item | Version | Note |
| --- | --- | --- |
| Go | go1.26.0 linux/amd64 | The module's `go` directive pulled the toolchain forward; P1 evidence records go1.25.5 because that build produced it |
| PostgreSQL | 16.14 | Ephemeral `--rm` container on 127.0.0.1:55432 |
| Node | v22.23.4 | Drives Vite and Playwright |
| Chrome for Testing | 151.0.7922.34 | Headless through playwright-core |
| React | 19.3.1 | Served once through the host import map |
| jsonschema | 4.26.0 | Independent envelope validation |

## Reproducing

P1 needs a reachable PostgreSQL. A disposable instance:

```sh
docker run -d --rm --name fons-f0-pg -e POSTGRES_PASSWORD=f0proto -e POSTGRES_DB=fons \
  -p 127.0.0.1:55432:5432 postgres:16
cd prototypes/f0
go run ./p1-ownership -out evidence/p1-ownership.json
```

P2 (build the guest first, then run the host, then validate envelopes):

```sh
cd prototypes/f0
GOOS=wasip1 GOARCH=wasm go build -o p2-processor/processor.wasm ./p2-processor/guest
go run ./p2-processor -wasm p2-processor/processor.wasm -out evidence/p2-processor.json
python3 p2-processor/schema-check.py
```

P4:

```sh
cd prototypes/f0
go run ./p4-windows-arm64/smoke -wasm p2-processor/processor.wasm -out evidence/p4-windows-arm64-linux.json
GOOS=windows GOARCH=arm64 go build -o bin/p4-windows-arm64.exe ./p4-windows-arm64/smoke
```

P3:

```sh
cd prototypes/f0/p3-react
pnpm install
pnpm build
node verify.mjs
```

## What is covered

- P1: the old transaction takes the ownership row before the instance-lock holder disconnects; stale epoch re-check, lock timeout (55P03), statement timeout (57014), deadlock (40P01), serialization conflict (40001), and two simultaneous takeovers where exactly one wins.
- P2: the nine-field request and both response forms, 64-bit values carried as decimal strings, truncated and duplicated responses, duplicate response keys, a failure response carrying a plan, wrong invocation, a trap after a valid write, byte limits, stderr limits, duplicate request keys, short buffers (-2), budget exhaustion (-4) with handles closed between calls, closed handles (-3), cross-instance handle reuse (-3), out-of-bounds pointers (-1), dependency registration, a two-stage pipeline, and a pre-registered p95 budget.
- P3: min/max_exclusive range checks on both bounds, per-plugin import isolation, shared React/SDK/theme/route contexts, digest verification for plugins and shared runtime entries, refusal of an older client SDK, a real 404 path, and a check that plugin bundles only import shared modules.
- P4: the probe logic for SQLite (including VACUUM INTO backup), the guest round trip, the four imports, deadline cancellation, and atomic staging-to-release publishing all pass on linux/amd64; native Windows arm64 execution is not recorded.

## What these prototypes still do not cover

| Area | Not covered |
| --- | --- |
| PostgreSQL | A true multi-process race where two Hosts start after the lock holder dies; production tuning and long-running contention |
| processor/v1 | Chains longer than two stages, sustained resource growth over long runs, four-platform runs, and a frozen performance baseline |
| React | Asset-retention windows for cached old pages, and compatibility samples across real previous releases |
| Windows arm64 | Native execution of every item above, the named-pipe management channel, and Windows file-locking behaviour |

## Cleanup

The PostgreSQL container is disposable:

```sh
docker rm -f fons-f0-pg
```
