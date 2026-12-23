# F1 SQLite headless application

English | [简体中文](f1-headless.zh-CN.md)

F1 now has a runnable local application: initialize SQLite, start one foreground Host, transform text, atomically save the result and receipt, query it, and recover after restart. This is an internal implementation of CORE-10, not a published Go SDK. The application composition root injects the example into the kernel; the kernel imports neither its business rules nor SQLite.

The maintainer deferred ARM64 on 2026-11-06 because the current product does not target it. Linux amd64 and Windows Server 2022 amd64 now have passing native [CI execution](https://github.com/molicherry/Fons/actions/runs/43073428294), including the ordinary-account SID/ACL denial case. Both ARM64 targets are deferred. F0's original Windows arm64 result remains blocked. This scoped delivery does not establish the original four-platform F1/F3/F4 exit conditions or change historical evidence.

This guide covers the default schema 1 build. [Optional processors](f2a-processors.md) need a separate build and an explicit, one-way schema upgrade. Use a fresh database for that example.

## Run the application

Use **Go 1.26.0**, a local filesystem, and the locked dependencies in the root `go.mod`/`go.sum`. The root module is independent of `prototypes/f0`. Node.js 22+ is needed only for development verification. Python 3 below only extracts an ID from a JSON response; it is not a Host dependency.

```sh
mkdir -p bin
GOTOOLCHAIN=local go build -o bin/fons ./cmd/fons
bin/fons --config var/demo/fons.json init --app-id demo --database sqlite --location app.sqlite
bin/fons --config var/demo/fons.json start
```

`start` runs in the foreground; use another terminal for the following commands. Relative database paths are resolved against the bootstrap file's directory. Initialization and restore reject canonical bootstrap collisions with the database, lock, WAL/SHM/journal and management socket before creating storage. Neither bootstrap nor database supports hard links. Bootstrap JSON is versioned, published without replacement with file/parent synchronization, and contains only the application ID, driver and location. Ordinary selections are authoritative in SQLite, not overwritten from this file.

```sh
cat > /tmp/fons-input.json <<'JSON'
{"record_id":"r-1","expected_revision":"0","text":"  ab中 c  "}
JSON
cat > /tmp/fons-target.json <<'JSON'
{"record_id":"r-1"}
JSON
bin/fons --config var/demo/fons.json status
bin/fons --config var/demo/fons.json command new-id \
  --command example.transform.put --contract-version 1.0.0 \
  --input /tmp/fons-input.json --json > /tmp/fons-id.json
FONS_OPERATION_ID=$(python3 -c 'import json; print(json.load(open("/tmp/fons-id.json"))["result"]["operation_id"])')
bin/fons --config var/demo/fons.json command invoke \
  --command example.transform.put --contract-version 1.0.0 \
  --operation-id "$FONS_OPERATION_ID" --input /tmp/fons-input.json
bin/fons --config var/demo/fons.json query invoke \
  --query example.transform.get --contract-version 1.0.0 --input /tmp/fons-target.json
bin/fons --config var/demo/fons.json command result \
  --command example.transform.put --operation-id "$FONS_OPERATION_ID" --input /tmp/fons-target.json
```

The result is `AB中 C`, revision `"1"`. Repeating the same invocation with the same ID and input returns the same result. Different content under that ID conflicts. An update requires the current revision; two requests with expected revision `"1"` produce one winner at revision `"2"`. Only ASCII U+0020 is trimmed and ASCII a–z uppercased; other Unicode, tabs and newlines remain unchanged. Input text is at most 1024 UTF-8 bytes.

`command new-id` is an explicit read-only convenience: it reads authorized window metadata and allocates the 79-byte ID locally. It never executes a command. Retain that ID and original input across retries. A lost write response returns `COMMIT_UNKNOWN`, retry=`reconcile`, preserving the operation ID. Query the original receipt or retry the original command through the same-source idempotency path. A missing receipt alone does not prove rollback. A new Host establishes the ownership barrier before admitting writes.

## Management and recovery

```sh
bin/fons --config var/demo/fons.json module preview --module example.transform --desired disabled
bin/fons --config var/demo/fons.json module set --module example.transform \
  --desired disabled --expected-revision 1 --operation-id disable-example-1 --wait-ms 5000
bin/fons --config var/demo/fons.json operation get --operation-id disable-example-1
bin/fons --config var/demo/fons.json stop --timeout-ms 5000
```

Stop acknowledges `accepted=true`, `effective=false`, state=`stopping`. The foreground process reports final completion on actual exit. Do not treat acknowledgement as released ownership. A second Host and offline maintenance use the same normalized fixed-slot lock. Linux socket directory/socket permissions are 0700/0600 with peer UID checks; Windows pipes use explicit account SID/SYSTEM ACLs. Remote management is not listening. The local deployment identity explicitly authorizes this example; no artificial user tables are created.

Use `start --recovery` for management without starting the example. It validates compatible control storage without running business migrations or silently replacing releases. Business checksum/release incompatibility therefore remains diagnosable; an incompatible control schema still requires maintenance. `module set` can save a repaired selection. Enabling in recovery stays nonterminal until normal startup establishes the actual runtime. Later repairs can supersede an older pending change, which is recorded as failed rather than blocking recovery forever or pretending it became effective.

The release is the SHA-256 of the executable used to initialize the store. Restart and ordinary restore use that same executable. The default build rejects a different release. To adopt the optional build, [upgrade from a snapshot in a new location and keep a rollback point](f2a-recovery.md). Disabling preserves records, receipts and migration history.

CLI input comes only from `--input PATH` or stdin `--input -`; use `--help` for all arguments. `--json` emits one `fons-control/v1` response. Offline migration emits the actual durable operation state: replaying failed never becomes success; unreconciled results retain their ID and exit 6. Exit codes: 0=success/explicit acceptance, 2=input/version, 3=permission, 4=conflict, 5=readiness/ownership, 6=reconciliation required, 1=other failure. Polling timeout preserves the operation ID and pending result.

## Single-store maintenance

After the foreground Host has actually stopped:

```sh
bin/fons --config var/demo/fons.json database migrate \
  --source primary --owner example.transform --operation-id verify-schema-1 --offline
bin/fons --config var/demo/fons.json database backup --out var/backup-1 --operation-id backup-1
bin/fons --config var/restored/fons.json database restore \
  --bundle var/backup-1 --location app.sqlite
bin/fons --config var/restored/fons.json start
```

Backup uses SQLite's snapshot API, including committed WAL content, and publishes the manifest last. A directory without `manifest.json` is incomplete. Backup is limited to 64 MiB in this first maintenance workflow. It requires a new/empty bundle directory. Restore validates exact snapshot bytes, digest, app identity, schema checksums and built-in release before modifying the destination; database and bootstrap names must be new. It creates a fresh ownership lineage/epoch and command window, discards old runtime observations and retains receipts. An old-window ID without a receipt cannot execute again. Existing receipts remain subject to current authorization.

All writers must be stopped in the maintenance window. A bundle cannot prove that a Host on another machine will never restart. This path supports one primary SQLite store without external sources or key material; it does not provide distributed restore or rollback of external effects.

## Verification and evidence

```sh
GOTOOLCHAIN=local go test -race -count=1 ./...
GOTOOLCHAIN=local go vet ./...
npm run verify:f1 -- --go /path/to/go1.26.0/bin/go
```

`verify:f1` retains a new temporary output directory by default, prints its path, and records commands, logs, environment, source hashes and outcomes. An explicit `--out` must be new or empty. Linux amd64 execution is required for the current acceptance run; cross-build output is reported separately. Tests exercise real SQLite, real subprocesses, native local sockets, deterministic commit barriers, JCS vectors, lifecycle cleanup, stale plans, revocation, malformed frames, lost responses, recovery and WAL backup/restore.

[Budgets](../tests/f1/budgets.json) are declared before measurement: 1 KiB text, 200 measured commands at concurrency 8 after 10 warmups, p95 ≤250 ms, p99 ≤1000 ms, throughput ≥20/s, errors=0 and peak Host RSS ≤256 MiB. These are local regression limits, not product service-level promises. The run retains latency percentiles, throughput, RSS and correctness observations. Fixed runtime bounds include 32 calls, four SQLite connections, 3-second command/busy limits, 1 MiB frames and JSON depth 64. Internal commands receive named read queries and owner-bound domain writers. The Host retains actual query evidence and revalidates it in the same commit transaction, including row revisions, absence and collection predicates. Each call permits at most 64 queries, 64 KiB input/result values and 1 MiB total dependency evidence; its read session closes when planning returns.

Native Windows amd64 checks use `npm run verify:f1:windows`. The Windows CI job provisions an ordinary second account for cross-account ACL rejection and removes it afterward. A manual native run needs `FONS_WINDOWS_TEST_USERNAME` and `FONS_WINDOWS_TEST_PASSWORD` for an independently provisioned ordinary local account; missing prerequisites produce a blocked result. This entry is separate from Linux performance acceptance, and compilation alone never passes native Windows acceptance.

The [acceptance mapping](f1-acceptance.md) distinguishes tested scope from unavailable platform and later-subsystem cases. Windows service installation, ARM64, public SDK compatibility, plugin/multi-source flows, online upgrades, purge and release-grade load/growth qualification remain outside this verified delivery. O02 distribution licensing is still undecided.
