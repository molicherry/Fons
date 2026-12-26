# Embedding a local Fons Host

English | [简体中文](go-preview.zh-CN.md)

The [notebook](../examples/notebook/go.mod) is a separate Go project. It imports only [the contracts](../sdk/go/module.go) and [the assembly package](../sdk/host/host.go) from Fons. This F3 preview uses Go 1.26.0 and one local SQLite file per Host. Pin the source revision in your build. SDK distribution and freezing the API remain in F4.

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

## Build an application

1. Supply the application ID, SDK protocol, release revision, fixed database path and modules to `host.Open`. Use `Create` only with an absent file. Supply local, thread-safe authentication and authorization functions. Keep credentials private to your adapter. Use `ChangeAccess` for short in-memory updates ordered with commits.

2. Declare exact module versions, required dependencies and append-only migration scripts. Register bounded worker and cleanup callbacks in `Scope`. A start callback receives the generation context. Stop admission with `Close`. If it times out, call again to join the same drain. A callback must actually exit to release its resources.

3. Pair a command and its projection, with `deployment` access and a retry window of one second to 30 days. Validate strict JSON with `host.Decode`. Normalize defaults and derive an exact target. The planner may read that owner's projection through `Lookup`. Return deterministic evidence of absence or revision. A plan cannot change the original target or discard a constraining read.

4. Trusted repositories bind values with placeholders. Use one SELECT per `Scan` and one INSERT, UPDATE or DELETE per `Exec`. Enforce the target and CAS in the owner SQL. A callback cannot extend the transaction lifetime. Trusted Go modules share a process and a database. Treat table ownership as a code-review boundary. Never accept SQL from a request.

5. Keep the same operation ID and input for retries. Use the original target for receipt lookup. Inspect `*fons.Error` for the retry instruction. After an unknown commit, drain and reopen the same slot, then check the receipt. Never regenerate a missing window. Inputs and results are bounded at 64 KiB. Each Host accepts 32 concurrent calls with a three-second deadline and rejects excess work explicitly.

## Offline upgrades

Stop the old process. Preserve its immutable executable and a consistent closed database, including any remaining WAL. Keep the original offline. Work on a separate copy. Advance `Revision` by one, provide `UpgradeFrom` as `sha256:` plus the previous executable digest and retain the same module, dependency, command, projection and window declarations. Only append owner migrations. An interrupted upgrade may leave the new schema with the previous selection. Reopen that copy with the same candidate and pin. If selection already advanced, reopen without the pin. Verify data and receipts before switching traffic. On failure discard the candidate and restart the intact old pair. An offline copy cannot recover later writes made after cutover.

[Notebook revision 1](https://github.com/molicherry/Fons/tree/4eb31799c42c0c9d3fee3567f5981db8b0cddfc5/examples/notebook) stores the journal. [Revision 2](https://github.com/molicherry/Fons/tree/fb0f0cd04a5cb40487ca2fe545e236ee9f498100/examples/notebook) adds a virtual byte count and a covering index. Revision 3 retains the count and drops the extra index. The `(item, revision)` primary key already supports reading the newest entry for an item. Freed pages are reusable and the file may keep its size. Upgrade 1 → 2 → 3 in order. Keep a stopped copy and its matching binary at each step. Pass `-upgrade-from sha256:<old-binary-digest>` to the next executable on its copy.

## Choosing the presentation layer

This revision uses `go/preview.2`. `host.Open` still accepts `go/preview.1` clients. Build with `-tags=fons_web` only for an application importing the optional [loopback handler](../sdk/host/web.go). An application which calls `Open` with no Web configuration creates no Web registry, session or listener. The binary digest is part of the selected release. Keep separate slots for different executables. An existing Web deployment also needs its matching `.web` directory, runtime pin, plugin pin and activation revision on restart or rollback.

Bind a private `127.0.0.1` listener first. Call `host.OpenWeb` with its exact address, the command ID, one slot, a plugin ID, immutable pins and the current activation revision. The initial revision is 0. After each change supply the latest revision even when reusing a pin. The caller supplies artifact directories for publication and may omit them on restart. The returned `Web` implements `http.Handler` and uses that command’s paired query. Stop accepting connections, close streams and the server, then close the Host. Bound connections and set HTTP deadlines as in [the notebook adapter](../examples/notebook/browser.go).

Keep `Issue` and `Revoke` inside the trusted adapter. Derive the user and role from local authentication. The notebook reads `NOTEBOOK_WEB` as a private JSON configuration. Its `session` action issues a short-lived browser grant and `revoke` takes a `session_id` from an authenticated editor. Each Web request checks that grant and runs through the same application policy. Local policy changes should also revoke corresponding Web sessions. Never paste tokens into URLs or logs. See the [CLI and real browser exercise](../tests/f3/notebook_checks.py).
