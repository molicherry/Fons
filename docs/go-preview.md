# Embedding a local Fons Host

English | [简体中文](go-preview.zh-CN.md)

The [notebook](../examples/notebook/go.mod) is a separate Go project. It imports only [the contracts](../sdk/go/module.go) and [the assembly package](../sdk/host/host.go) from Fons. This F3 preview uses Go 1.26.0 and one local SQLite file per Host. Pin the source revision in your build. Check [the F4 staging procedure](f4-preview.md) for the API inventory and offline template. The [SDK comparison](f4-compatibility.md) covers both preview protocols on Linux and Windows Server 2022 amd64. The [source freeze](f4-freeze.md) covers this reviewed protocol. Keep the sparse preview and the [full module kit](f4-sdk-kit.md) in separate caches. Public v1 remains open.

[Linux evidence](f3-preview.md#external-app) covers the compatible pairs, rejection cases, pressure, cleanup and resource use. To reproduce it use [the independent application commands](f3-acceptance.md#application-run). Only the idle diagnostic sets `NOTEBOOK_IDLE_REPORT=1` to request one last worker count at EOF before draining.

## Try the notebook

Run in a disposable checkout with the dependencies cached. The developer replacement in `go.mod` points at the local repository. This Linux example uses a private directory. The two ephemeral credentials stay in the local environment and the pipe. Use a secret provider for a real deployment.

```sh
cd examples/notebook
export GOWORK=off GOTOOLCHAIN=local
dir=$(mktemp -d)
go build -mod=readonly -trimpath -buildvcs=false -ldflags="-s -w" -o "$dir/notebook" .
export NOTEBOOK_EDITOR=$(openssl rand -hex 32)
export NOTEBOOK_READER=$(openssl rand -hex 32)
printf '{"action":"query","name":"example.workspace.get","token":"%s","data":{"record_id":"one"}}\n' "$NOTEBOOK_READER" |
  "$dir/notebook" -db "$dir/notes.db" -create
unset NOTEBOOK_EDITOR NOTEBOOK_READER
```

The first line reports readiness. One response follows each request line. End of input drains the Host. Omit `-create` when reopening. `new` takes a command name and input and returns an operation ID. `invoke` takes the same fields and `operation_id`. `result` takes the command name, operation ID and target. `query` takes the projection name and target. Each line carries its own `token` and may set `timeout_ms` up to 3,000. The adapter refuses messages reaching its 64 KiB scanner limit. The sample grants last an hour. See [the handler](../examples/notebook/main.go) and [the input contracts](../examples/notebook/journal.go).

### Build outside the framework checkout

For an offline Linux build of application 4 with the measured `go/preview.2` SDK, start at the repository root with full Git history, Go 1.26.0, Python 3.12 and the locked third-party modules already in the Go download cache. Use an absolute temporary directory outside the repository. The [export helper](../tests/f3/notebook_build.py) reconstructs the measured sources and a private module cache. It removes the development replacement. The application has its own module path and imports only `sdk/go` and `sdk/host` from Fons.

```sh
set -eu
notebook_dir=$(mktemp -d)
python3 -B - "$notebook_dir" <<'PY'
from pathlib import Path
import sys

sys.path.insert(0, "tests/f3")
from notebook_build import Consumer
from review_notebook import export_identity

app = "fea5beefe74e776785cc2a55e5d4ebfd50d0ceec"
bundle = Consumer(Path(sys.argv[1]), app, app)
pin = bundle.record["sdk"]
digest, sums = export_identity(app, pin["version"])
if digest != pin["zip_sha256"] or list(sums) != bundle.record["sdk_checksums"]:
    raise SystemExit("SDK export changed")
print(pin["version"], pin["zip_sha256"])
PY
(
  cd "$notebook_dir/consumer"
  export GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS= GOPROXY=off
  export GOMODCACHE="$notebook_dir/modules"
  go mod verify
  go build -mod=readonly -trimpath -buildvcs=false -ldflags="-s -w" -o "$notebook_dir/notebook" .
)
go version -m "$notebook_dir/notebook"
```

Look for `fons.dev/fons` with its version and checksum in the output. Use `$notebook_dir/notebook` in the earlier launch example with a new database. Keep the preview cache isolated. This test export includes a subset of the repository. Do not install it in a shared Go cache. For an actual deployment, retain the original binary and digest along with the slot. The measured headless binary SHA-256 is `5412f41432dc44e5afabc2d08116b8d6c30966e4c7fb9ba64896fd616c2d0cbd`. Compare only under the same Linux amd64 toolchain and flags.

## Build an application

1. Supply the application ID, SDK protocol, release revision, fixed database path and modules to `host.Open`. Use `Create` only with an absent file. Supply local, thread-safe authentication and authorization functions. Keep credentials private to your adapter. Use `ChangeAccess` for short in-memory updates ordered with commits.

2. Declare exact module versions, required dependencies and append-only migration scripts. Register bounded worker and cleanup callbacks in `Scope`. A start callback receives the generation context. Stop admission with `Close`. If it times out, call again to join the same drain. A callback must actually exit to release its resources.

3. Pair a command and its projection, with `deployment` access and a retry window of one second to 30 days. Validate strict JSON with `host.Decode`. Normalize defaults and derive an exact target. The planner may read that owner's projection through `Lookup`. Return deterministic evidence of absence or revision. A plan cannot change the original target or discard a constraining read.

4. Trusted repositories bind values with placeholders. Use one SELECT per `Scan` and one INSERT, UPDATE or DELETE per `Exec`. Enforce the target and CAS in the owner SQL. A callback cannot extend the transaction lifetime. Trusted Go modules share a process and a database. Treat table ownership as a code-review boundary. Never accept SQL from a request.

5. Keep the same operation ID and input for retries. Use the original target for receipt lookup. Inspect `*fons.Error` for the retry instruction. After an unknown commit, drain and reopen the same slot, then check the receipt. Never regenerate a missing window. Inputs and results are bounded at 64 KiB. Each Host accepts 32 concurrent calls with a three-second deadline and rejects excess work explicitly.

## Module work and shutdown

Each module generation supports up to 32 concurrent `Scope.Go` tasks and 128 `Scope.OnClose` registrations. Use names of 1–127 UTF-8 bytes without NUL. Check each return value. Dispose of any resource whose registration failed. A worker slot becomes available after the function returns.

A worker can complete successfully. Any failure except cancellation during shutdown blocks new calls on this Host and ends its Web streams. `Close` still waits for registered work and reports the failure without exposing the worker's error. Drain and reopen the Host. These limits cover registered work only. Native code is trusted.

## Offline upgrades

Stop the old process. Preserve its immutable executable and a consistent closed database, including any remaining WAL. Keep the original offline. Work on a separate copy. Advance `Revision` by one, provide `UpgradeFrom` as `sha256:` plus the previous executable digest and retain the same module, dependency, command, projection and window declarations. Only append owner migrations. All changed owners must show either the old schemas together or the complete new schemas together. Mixed positions are rejected. For Web, supply the exact current activation revision. The Host checks it before migrations and again at activation. An interrupted upgrade may leave the new schema with the previous selection. Reopen that copy with the same candidate and pin. If selection already advanced, reopen without the pin. Verify data and receipts before switching traffic. On failure discard the candidate and restart the intact old pair. An offline copy cannot recover later writes made after cutover.

[Notebook revision 1](https://github.com/molicherry/Fons/tree/4eb31799c42c0c9d3fee3567f5981db8b0cddfc5/examples/notebook) stores the journal. [Revision 2](https://github.com/molicherry/Fons/tree/fb0f0cd04a5cb40487ca2fe545e236ee9f498100/examples/notebook) adds a virtual byte count and a covering index. Revision 3 retains the count and drops the extra index. The `(item, revision)` primary key already supports reading the newest entry for an item. Freed pages are reusable and the file may keep its size. Revision 4 changes the program without adding migrations. Upgrade 1 → 2 → 3 → 4 in order. The [measured revision 3](f3-attached.md#external-app) and a rebuild of application 3 against today's SDK have different digests. A same-revision rebuild cannot replace the selected program. Keep a stopped copy and its matching binary at each step. Pass `-upgrade-from sha256:<old-binary-digest>` to the next executable on its copy.

## Choosing the presentation layer

This revision uses `go/preview.2`. `host.Open` still accepts `go/preview.1` clients. Build with `-tags=fons_web` only for an application importing the optional [loopback handler](../sdk/host/web.go). An application which calls `Open` with no Web configuration creates no Web registry, session or listener. The binary digest is part of the selected release. Keep separate slots for different executables. An existing Web deployment also needs its matching `.web` directory, runtime pin, plugin pin and activation revision on restart or rollback.

Bind a private `127.0.0.1` listener first. Call `host.OpenWeb` with its exact address, the command ID, one slot, a plugin ID, immutable pins and the current activation revision. The initial revision is 0. After each change supply the latest revision even when reusing a pin. The caller supplies artifact directories for publication and may omit them on restart. The returned `Web` implements `http.Handler` and uses that command’s paired query. Stop accepting connections, close streams and the server, then close the Host. Bound connections and set HTTP deadlines as in [the notebook adapter](../examples/notebook/browser.go).

Keep `Issue` and `Revoke` inside the trusted adapter. Derive the user and role from local authentication. The notebook reads `NOTEBOOK_WEB` as a private JSON configuration. Its `session` action issues a short-lived browser grant and `revoke` takes a `session_id` from an authenticated editor. Each Web request checks that grant and runs through the same application policy. Local policy changes should also revoke corresponding Web sessions. Never paste tokens into URLs or logs. See the [CLI and real browser exercise](../tests/f3/notebook_checks.py).
