# F2 native acceptance on amd64

English | [简体中文](f2-acceptance.zh-CN.md)

The [processor acceptance](f2a-acceptance.md) defines the frozen Wasm profile and [coordinated local recovery](f2a-recovery.md). The [workspace](f2-workspace.md) runs Web and data profiles independently or together. Each build has its own executable checks. Read the [Web v1 contract](web-v1.md) before changing the runtime, a shared import or a release.

## Reproduction

Use a clean committed checkout, Go 1.26.0, Node 24 and a Python virtual environment. Install the [validators](../prototypes/f0/requirements.txt). On Linux amd64 provide Chromium 154, Redis 8.0.2 and a disposable PostgreSQL 17.12 UTF-8 cluster on a private socket. The test identity must be able to create and drop its own databases. The verifier launches temporary Redis processes and builds each Web project from its lockfile. Write results to a new directory outside the checkout.

```bash
python3 -m pip install -r prototypes/f0/requirements.txt
export FONS_TEST_PG="postgres:///postgres?host=$PG_SOCKET_DIR&sslmode=disable"
export FONS_TEST_REDIS_SERVER="$(command -v redis-server)"
export FONS_F2_BROWSER="$(command -v chromium)"
npm run verify:f2 -- --go "$(command -v go)" --out "$(mktemp -d)/f2"
```

Set `PG_SOCKET_DIR` to the absolute directory of the running test server first. Never use a live application cluster. The [Windows Server 2022 workflow](../.github/workflows/f2-workspace.yml) verifies the PostgreSQL binary archive, creates a temporary loopback server, and runs `npm run verify:f2:windows` with a native browser. Redis process checks, race detection and the five workload profiles run on Linux. Use the [F2a commands](f2a-acceptance.md) for the default and processor regression runs with the previous Host pinned.

## Evidence to inspect

| Area | What to check in `report.json` |
| --- | --- |
| Default and optional builds | Dependency list hash and stripped binary hash for the default build. Separate Web, data and combined binaries. |
| A08 | Independent graphs and release pins, SDK lifecycle tests, browser cases and both views rendered after external writes. Compare with the [Web v1 lock](../tests/f2/web-v1.json). |
| A01 and A09 | PostgreSQL blocking at P2, change of term and epoch, preserved lineage, single committed effect, source fencing and reconnect. Redis lost reply and restart are checked on Linux. |
| A10 | At P8 the child exits inside the transaction after both inbox and effect writes. Check rollback, then the post-commit exit, redelivery, and a single effect. At P9 check the external effect after worker death and reconciliation. |
| SQL contracts | Both engines execute the attachments, reject invalid updates and select `tasks_due` on the skewed fixture. Check the SQL, plans and observed state transitions. |
| A12 subset | Check every measured round against the [bounded workload](../tests/f2/budget.json). Keep notification latency, save latency and processor latency separate. |
