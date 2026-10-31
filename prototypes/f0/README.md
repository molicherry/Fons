# F0 risk prototypes

Throwaway prototypes for the F0 experiments in
[docs/implementation-plan.zh-CN.md](../../docs/implementation-plan.zh-CN.md).
Nothing here is a published SDK, and no result here makes the framework
runnable.

| Experiment | Status | Evidence |
| --- | --- | --- |
| P1 PostgreSQL ownership, instance lock, epoch ordering | passed | `evidence/p1-ownership.json` |
| P2 processor/v1 over wazero with a real Go guest | passed | `evidence/p2-processor.json` |
| P3 React shared runtime for independently built plugins | passed | `evidence/p3-react.json` |
| P4 Windows arm64 native execution | blocked | `evidence/p4-windows-arm64.json` |

## Toolchain actually used

| Item | Version | Note |
| --- | --- | --- |
| Go | go1.26.0 linux/amd64 | The module's `go` directive pulled the toolchain automatically; P1/P2 evidence records go1.25.5, which is what produced those binaries |
| PostgreSQL | 16.14 | Ephemeral `--rm` container on 127.0.0.1:55432 |
| Node | v22.23.4 | Drives Vite and Playwright |
| Chrome for Testing | 151.0.7922.34 | Headless through playwright-core |
| React | 19.3.1 | Shared through the host import map |

## Reproducing

P1 needs a reachable PostgreSQL. A disposable instance:

```sh
docker run -d --rm --name fons-f0-pg -e POSTGRES_PASSWORD=f0proto -e POSTGRES_DB=fons \
  -p 127.0.0.1:55432:5432 postgres:16
cd prototypes/f0
go run ./p1-ownership -out evidence/p1-ownership.json
```

P2 and P4:

```sh
cd prototypes/f0
GOOS=wasip1 GOARCH=wasm go build -o p2-processor/processor.wasm ./p2-processor/guest
go run ./p2-processor -wasm p2-processor/processor.wasm -out evidence/p2-processor.json
go run ./p4-windows-arm64/smoke -wasm p2-processor/processor.wasm -out evidence/p4-windows-arm64-linux.json
```

P3:

```sh
cd prototypes/f0/p3-react
pnpm install
pnpm build
node verify.mjs
```

## Cleanup

The PostgreSQL container is disposable:

```sh
docker rm -f fons-f0-pg
```
