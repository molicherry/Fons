# Run the optional F2 workspace

English | [简体中文](f2-workspace.zh-CN.md)

This example saves an uppercase record, shows changes in two independent React plugins, and can deliver an event to a primary-store consumer. The [Web SDK](web-v1.md) describes the extension contract. See [native acceptance](f2-acceptance.md) for reproducible results and limits.

See [coordinated backup, isolated restore and rollback](f3-recovery.md) before moving a workspace or its services.

## Choose the executable

| Build from the repository root with Go 1.26.0 | Scope |
| --- | --- |
| `go build ./cmd/fons` | Default [F1](f1-headless.md) with local SQLite |
| `go build -tags fons_wasm ./cmd/fons` | [F2a processors](f2a-processors.md) including [backup and rollback](f2a-recovery.md) |
| `go build -tags fons_web ./cmd/fons-workspace` | F2b Web on SQLite |
| `go build -tags fons_data ./cmd/fons-workspace` | F2c headless with optional services |
| `go build -tags 'fons_data fons_web' ./cmd/fons-workspace` | Web and data in one workspace |
| `go build -tags 'fons_data fons_web fons_recovery' ./cmd/fons-recovery` | Separate [offline recovery](f3-recovery.md) utility |
| `go build -tags 'fons_data fons_web fons_service' ./cmd/fons-service` | Optional Windows SCM entry point |

Use a fresh private directory per workspace. Keep the database, workspace.json, web directory and all configured stores together. F2a recovery recognizes only its own SQLite and processor inventory. Never point it at workspace storage. The workspace uses the built-in transformation and has no Wasm loader. A Web build starts no listener unless a runtime is configured. Sources, events, tasks, cache and facts are individually opt-in.

## Open the two-plugin example

Run these Bash blocks in order in the same shell on Linux amd64. The build uses Node 24 and separate lockfiles. Each new release lives in its own digest directory. The Host copies and verifies those directories and needs no Node process to serve them. Windows uses the same JSON on standard input and the native .exe over a named pipe. Use a directory protected by the local account ACL.

```bash
set -e
umask 077
root=$(mktemp -d)
bin="$root/fons-workspace"
go build -tags 'fons_data fons_web' -o "$bin" ./cmd/fons-workspace
for project in web examples/web/editor examples/web/inspector
do
  (cd "$project" && npm ci --ignore-scripts --no-audit --no-fund && npm run build)
done

node -e '
  const runtime = require("./web/dist/pin.json")
  console.log(JSON.stringify({app_id:"studio",primary:"sqlite",events:true,tasks:true,
    runtime_dir:runtime.path,runtime_release:runtime.release}))
' | "$bin" init -root "$root/data"

call_workspace() {
  local input=${2:-'{}'}
  printf '%s\n' "$input" | "$bin" call -root "$root/data" "$1"
}
"$bin" serve -root "$root/data" > "$root/status.json" &
host_pid=$!
for attempt in {1..100}
do
  if [ -s "$root/status.json" ]; then break; fi
  kill -0 "$host_pid"
  sleep 0.1
done
call_workspace status
```

The next block installs and activates the editor and inspector. Use only artifacts obtained from publishers you trust. In this local build the trusted pin comes from the build itself. For distribution, get it through a separately authenticated channel.

```bash
change_ui() {
  local request
  request=$(node -e '
    const [action, name, rev, op] = process.argv.slice(1)
    const pin = require("./examples/web/"+name+"/dist/pin.json")
    console.log(JSON.stringify({action, operation_id:op, plugin_id:"fons-example."+name,
      release:pin.release, expected_revision:rev,
      ...(action==="install" ? {path:pin.path} : {})}))
  ' "$@")
  call_workspace web.change "$request"
}
for plugin in editor inspector
do
  change_ui install "$plugin" 0 "install.$plugin.1"
  change_ui activate "$plugin" 0 "activate.$plugin.1"
done
call_workspace web.status
call_workspace web.issue '{"subject":"alice","role":"editor"}'
```

Open the exact `web` URL printed by `status`, enter the token in the login form, and keep it out of URLs, logs and screenshots. Select **新建记录**, open `draft`, enter text and press Ctrl+Enter. The inspector updates after commit. A separate `reader` session sees only the inspector. Tokens expire after one hour or at Host shutdown. Use `web.revoke` with `session_id` to end access earlier. Switching the login cookie revokes the previous session, including other tabs.

## Check writes and reconcile a lost reply

The `fons_web` executable reuses a small set of prepared SQL statements for record commands on SQLite. The two pools share a four-connection limit. Reads use up to three dedicated connections and can also borrow the idle writer. Each request still supplies its own values and must pass current authorization, ownership and revision checks. The choice requires no schema change, background process or configuration. A restart discards all prepared statements. Recover a lost reply using the operation ID below.

The local control channel uses the current OS identity with deployment authority. It accepts one JSON object per invocation. The same command window and receipt protocol also works headless. Create one operation ID per intent and keep the exact request until the result is known.

```bash
window=$(call_workspace record.window)
op=$(node -e '
  const w=JSON.parse(process.argv[1])
  console.log([w.window_epoch,w.now_ms,require("node:crypto").randomBytes(16).toString("hex")].join("."))
' "$window")
body=$(printf '{"operation_id":"%s","input":{"record_id":"check","expected_revision":"0","text":"  alpha  "}}' "$op")
call_workspace record.put "$body"
call_workspace record.put "$body"
call_workspace record.result "{\"operation_id\":\"$op\"}"
call_workspace record.get '{"record_id":"check"}'
call_workspace event.status '{"source_id":"primary"}'
```

Both submissions return the same result. The record is `ALPHA` at revision `1`. An absent workspace record has revision `0`. Decimal revisions and timestamps are strings on the wire. A retry cannot change the input, window or binding. After `COMMIT_UNKNOWN`, use `record.result` for the original operation. The Host resolves the original storage by window even after rebinding. Missing, offline or unconfirmed outcomes require investigation. Do not invent a new operation. The command retry window is 24 hours. A request outside the window has no replay guarantee.

## Observe and repair execution

Only the local operator can enable the example counter. Its grant starts at revision 1, disabled. Grant five minutes, submit an idempotent increment and inspect the queue. Repeat the same key to obtain the original task. The task worker polls every 250 ms. The example checks the same task ID twice and waits up to 50 polls for success and event acknowledgement. If it times out, inspect the printed states before stopping. A queued task can finish after restart while the grant remains valid.

```bash
until_ms=$(node -p 'Date.now()+300000')
call_workspace task.grant "{\"expected_revision\":\"1\",\"expires_at_ms\":\"$until_ms\"}"
task=$(call_workspace task.submit '{"idempotency_key":"demo-01"}')
replay=$(call_workspace task.submit '{"idempotency_key":"demo-01"}')
test "$task" = "$replay"

await_example() {
  local attempt row events
  for attempt in {1..50}
  do
    row=$(call_workspace task.get "$task")
    events=$(call_workspace event.status '{"source_id":"primary"}')
    if node -e '
      const task = JSON.parse(process.argv[1])
      const stream = JSON.parse(process.argv[2])
      const delivered = stream.last_sequence !== "0" &&
        stream.acknowledged_sequence === stream.last_sequence
      process.exit(task.state === "succeeded" && delivered ? 0 : 1)
    ' "$row" "$events"
    then
      printf '%s\n' "$row" "$events"
      return 0
    fi
    sleep 0.1
  done
  printf '%s\n' "$row" "$events" >&2
  return 1
}
await_example
call_workspace task.list
call_workspace execution.status
```

Use the latest `grant_revision` and `expires_at_ms` of `"0"` to revoke. The worker checks the live grant and the processor identity again. Call `task.cancel` or `task.resume` with a task ID only after checking its state and the failure reason. `task.list` accepts `after_task_id` and returns up to 64 authorized summaries. `task.retire` takes `task_ids`. Only eligible local terminal tasks older than 24 hours can retire. The same key can create a new effect after explicit retirement.

For a minute schedule, pass this object to `task.schedule`. Change `enabled` to false with the current expected revision to stop future firings. Each revision starts after its effective minute. Existing tasks retain their original identity.

```json
{"schedule_id":"one-minute","expected_revision":"0","expression":"* * * * *","timezone":"UTC","misfire_policy":"bounded-catch-up","catch_up_limit":2,"enabled":true}
```

`cron/v1` uses five numeric fields and IANA 2025c. Do not restrict both day fields. Use `skip`, `coalesce` or `bounded-catch-up` with a limit of 1–64. `task.scan` takes `schedule_id`. An absent local time never fires. A repeated local time has two UTC instants. A clock rollback cannot lower the stored watermark. An external-effect application must supply its own authorized adapter and result evidence via [the queue](../internal/modules/tasks). The example CLI never accepts a remote target. Unknown external effects stop until reconciled.

The workspace serializes requests with the same operation ID before planning. Distinct IDs can proceed independently up to the existing 128-operation limit. The source and Host admission budgets still apply. Cancellation stops waiting. The database transaction independently checks the current revision, receipt and command window.

When events are enabled, up to two record commands at a time can borrow PostgreSQL connections for writes on the active stream. While waiting for a publishing permit, a command occupies one of the 32 source queue positions and leaves regular execution slots free. It must still obtain both source and Host admission before writing. Reads, planning, unrelated updates, delivery and SQLite writes bypass this limit. Cancellation, a stale binding or an unresolved prior commit can still stop the waiting command.

When a PostgreSQL business store confirms its first 128 command receipts, one subsequent writer can take a separate statistics sample of the index columns in small, owned receipt and outbox tables with no positive row estimate. This one-time attempt per open store has a 200 ms context and a 20 ms lock timeout. It runs outside the business transaction and cannot substitute for the ownership check. It changes no server settings. Continue regular PostgreSQL maintenance.

The event worker handles at most 64 deliveries per source in a turn. When at least one source reaches 64 and the entire turn succeeds, it checks all ready sources again immediately. Idle polling stays at 250 ms and errors delay the next attempt by 250 ms. No delivery is claimed in advance for a future turn.

The record, receipt, stream sequence and outbox entry commit in the business store. The primary consumer commits its inbox and counter together, then acknowledges the original claim. Compare `last_sequence` with `acknowledged_sequence` in `event.status`. After five failed attempts fix the cause and send `source_id`, `event_id` and `expected_attempt` to `event.resume` using `failed_event_id` and `failed_attempt`. Each explicit request permits one more claim. Never skip a failed head event.

Advance `event.retire` with `source_id`, a unique `operation_id` and `new_floor` equal to the first sequence to retain. Retire up to 64 fully acknowledged events per batch, after the 24-hour retention period and consumer confirmation. Resume an interrupted retirement with the original request. Watch the 32,768 retained event and task limits and the 4,096 active task limit. Capacity exhaustion rejects new work.

## Switch and retire Web releases

Save the L1 digest before building L2. For an editor upgrade publish a new version, rebuild just its project, then use `change_ui install editor 0 install.editor.2` and `change_ui activate editor 1 activate.editor.2`. The expected value for activation is the current selection revision from `web.status`. The install operation always uses zero. A browser with an old binding must refresh before writing.

Roll back with `web.change` using `action=activate`, `plugin_id=fons-example.editor`, the retained L1 `release`, a new `operation_id` and the live `expected_revision`. Only install carries a `path`. This changes the selection and preserves later records. `disable` leaves the selection protected. A deselected release can be explicitly removed via `retire` after `retained_until_ms`. `web.gc` rechecks references before sweeping eligible directories. Keep an independent verified copy if future rollback is required.

To stop the example cleanly, run the last block. Start again with the same binary, `-root` and source settings. Reissue a login token after restart.

```bash
call_workspace stop
wait "$host_pid"
printf 'Workspace retained in %s\n' "$root"
```

## Select PostgreSQL and Redis

For a separate headless exercise, initialize a new root using the data build. Supply only the following JSON to `init` and reuse the same control commands. Choose `sqlite` or `postgres` for `primary`. For a Web combination also supply `runtime_dir` and `runtime_release`. Keep connection values in the Host environment. Use private stores and provision database access before init. Do not edit the saved identity or feature flags in place.

```json
{"app_id":"studio","primary":"postgres","sources":true,"events":true,"tasks":true,"cache":true,"facts":true}
```

| Environment variable | Value and use |
| --- | --- |
| `FONS_PRIMARY` | PostgreSQL URL for the primary at init and every start. Use a dedicated empty UTF-8 database with migration rights. The adapter checks PostgreSQL ≥ 16. The tested version is 17.12. |
| `FONS_SOURCE_RECORDS` | URL for a different PostgreSQL database. One dedicated target per identity. Provide the variable before starting the Host. Only the reference name enters the registration. |
| `FONS_CACHE` | Disposable standalone Redis 8 primary, DB 0. Set finite maxmemory, `allkeys-lru` and `appendonly no`. |
| `FONS_FACTS` | Separate standalone Redis 8 primary, DB 0. Start empty. Set `appendonly yes`, `appendfsync always`, `no-appendfsync-on-rewrite no`, `aof-load-truncated no` and `maxmemory-policy noeviction`. |

Use an isolated socket or authenticated, certificate-verified transport. Redis accepts `unix://`, `redis://` or `rediss://` URLs without query options. The adapter checks topology and reads required settings using INFO and CONFIG GET. Keep administrative configuration fixed while writes are open. Use neither replicas nor automatic failover. Never reuse a production database for the disposable acceptance suite.

Pass these two objects to `source.register` and `source.rebind` in order. Confirm `source.status` after each operation. A switch changes where future operations execute. It copies no records. A second module, `example.reference/display`, stays on the primary until separately rebound. Use `source.reference` with a record ID to inspect this display-only projection.

```json
{"operation_id":"register.records","source_id":"store","connection_ref":"FONS_SOURCE_RECORDS"}
```

```json
{"operation_id":"bind.records","owner_id":"example.transform","binding_id":"records","source_id":"store","expected_revision":"1"}
```

On source loss, restore connectivity and use `source.refresh` with `source_id`. Verify the original storage identity and the new generation. Rebinding to `primary` requires a new operation ID and current revision. On primary lock loss stop the old Host and reconcile before reopening. New owners must acquire the primary lock and advance both primary and target fences. An unfamiliar lineage stays blocked. The workspace offers no general cross-database transaction. Limits are in the [versioned budget](../tests/f2/budget.json).

`cache.get` accepts `record_id`. It can serve a display value up to 30 seconds old. A miss or Redis failure uses SQL. Generation, revision and tombstone checks protect against delayed fills. Business decisions, authorization, command receipts and protected browser queries use the authoritative database.

After SQL commits, optional cache work has a 25 ms context budget. A writer does not queue behind cache connection setup. A write can advance an existing projection or cancel a pending refill. When no fill is requested, the built-in record owner skips the script at revision 1. There is no earlier positive revision in the same generation. A display miss can rebuild the field. Each generation starts with one speculative fill available to an uncontended writer. Further attempts require an explicit display request. Several requests together enable at most one attempt. Rebuilding reserves the field before reading SQL, including on receipt replay. Up to 4,096 fields share a generation. A response with `cached: false` reports the SQL value. Never resubmit a successful command because the cache was unavailable.

Every new cache connection, including a replacement or a larger pool, checks the server role, topology, memory policy, append-only mode and absence of the fact dataset before it can use projections. Keep administration and endpoints stable for the lifetime of each connection. The first probe uses the existing `EXISTS` permission. A cache outage never turns a fact service into a cache.

One caller can spend up to the 200 ms connection budget on the initial check. Once the pool has opened, the optional read has a 75 ms context budget. On a cache transport failure, subsequent display requests on that generation read from SQL for 1 second before probing again. The failure does not disable conditional updates. An ordinary miss can still trigger a refill. SQL reads and refills use their own limits. These budgets do not bound the entire request.

The standalone workspace, recovery and Windows service programs built with `fons_data` disable go-redis diagnostics for their own process to reserve stderr for command errors. Use the public error, `cached` flag and service-side monitoring to diagnose availability. The [Redis adapter](notes/implemented/architecture/2026-12-24-offline-storage-errors.md) strips the endpoint from dial failures before logging. Opening or closing an adapter does not replace the calling application’s logger.

### Redis fact maintenance

1. Stop all old writers, verify the Redis configuration and call `facts.status` and `facts.inspect`. Keep the SQL-reserved `storage_identity` and observed `previous_writer`. Only an uninitialized, empty store accepts an empty previous writer.
2. For each uncertain operation on a detached writer, send `previous_writer` and `operation_id` to `facts.review`. This read-only probe verifies ownership history and the receipt digest. Review the key, version and original value. A missing receipt alone proves nothing about an interrupted send. Keep writes closed until the operator resolves every pending effect.
3. Only after both checks, send `storage_identity`, `previous_writer`, `writers_stopped=true` and `reconciled=true` to `facts.open`. This checks and rotates the writer token. A lost reply requires a new inspection. The Host never auto-opens fact writes.
4. `facts.put` takes the object below. `facts.get` takes `key`. `facts.receipt` takes `operation_id` while attached. Reuse the exact intent. An unknown reply blocks unrelated writes. Close with `facts.close`. A Redis restart invalidates the handle and requires another maintenance window.

```json
{"operation_id":"op.a","key":"fact","expected_revision":"0","value":{"name":"oak"}}
```

This limited profile permits 4,096 objects, 4 KiB per JSON input and 32,768 permanent receipts. There is no automatic pruning. Plan capacity before enabling it. Linux process termination followed by intact AOF replay on the same disk lost zero acknowledged writes. Use the [offline procedure](f3-recovery.md) to restore a complete combination into empty targets. Host power loss, damaged media and cluster failover remain outside this evidence. Keep maintenance privileges and backups independent of the live Host.

<a id="shutdown"></a>

## Shutdown and recovery checks

A local `stop`, Linux SIGTERM, Ctrl+C or a Windows service stop closes admission and scheduling. The Host drains local requests, HTTP and workers against a shared five-second deadline. It checks the primary and closes the pools before releasing the instance lock. Incomplete reads are interrupted. The local `stop` reply acknowledges the request. Wait for the process or SCM to finish and check its exit status before backup or takeover.

If a write cannot be confirmed or the deadline expires, keep other writers fenced. A blocked driver may retain the lock until it returns or the process exits. The first unresolved shutdown may create `shutdown.pending.json` beside `workspace.json`. The file contains a reason, epoch, timestamp and `primary_commit_confirmed=false`. The next `status` reports `shutdown_diagnostic=true` while the file is present or cannot be inspected. A disk failure may also prevent recording the notice.

Preserve the original files. Check the authoritative storage identity and owner, command receipts, task attempts, event acknowledgements and independent targets before resuming. Query by the original operation ID. Archive the diagnostic after reconciliation so a future incident can record its own evidence. Never use absence of the file as proof of a commit or delete a held lock file.

## Optional Windows service

The Windows-only `fons-service` uses the same workspace with `fons_service` plus `fons_data`, `fons_web` or both. Building it does not install a service. Use a private local NTFS directory and a dedicated low-privilege identity with service logon rights. Give it read and execute access to a separately protected executable and write access only to its own state. Initialize with `fons-workspace init` under that account before registration. Run management calls as the same identity. Provision required connection variables through the deployment environment and keep secrets out of the service command line.

The SCM binary path can take this form. The registered name and `-name` must match. The service accepts an absolute, clean root and a loopback address. Choose a fixed free port for a Web workspace.

```text
"C:\Fons\bin\fons-service.exe" -name FonsWorkspace -root "C:\Fons\state" -listen 127.0.0.1:8173
```

Use SCM to start and stop the registered service. Running status follows primary readiness. Inspect the service-specific exit code when Windows reports 1066. Codes 10–12 indicate access, missing files or invalid readiness. Codes 20–29 cover configuration, ownership, migrations, listener, artifacts and other workspace errors. Codes 30–32 identify a stop timeout, an unconfirmed outcome or a diagnostic write failure. Code 40 denotes a database driver error and 1 is unclassified. No error text or credentials are sent to SCM.

After a clean stop, follow the [offline procedure](f3-recovery.md) under the deployment account. Pass the original service executable to `-host` and keep its exact bytes for rollback. The offline utility creates a separate root. It never registers, starts or reconfigures a service.

Web publication verifies the current user SID and an exact protected directory ACL for that user and SYSTEM. A service SID added to a different account's artifact tree breaks the deployment contract. Do not recursively change that ACL. The [native test](../internal/workspace/service_windows_test.go) uses LocalService only on a disposable runner. On a shared machine other services under LocalService have the same user identity and would share the management trust boundary.
