# Coordinated workspace backup and rollback

English | [简体中文](f3-recovery.zh-CN.md)

Use this offline utility with a [workspace](f2-workspace.md). Keep a separate copy of the exact source executable and its service configuration. For the processor Host and its Wasm artifacts, follow [F2a recovery](f2a-recovery.md). The default `cmd/fons` has no new dependencies or management endpoints.

## After an interruption

Keep writers and external dispatch stopped. A missing response or a nonzero exit can follow a completed publication. Use this table before deciding to retry. The [Linux recovery results](f3-stability.md#recovery) describe the faults exercised.

| Incident | First check | When to stop |
| --- | --- | --- |
| Command reply lost during restart | [Look up every original operation](#interrupted-http) under current authorization. | Stop if authority, window, identity or result is uncertain. |
| Backup output lost | [Verify](#verify) with the pin from independent storage. | If the pin is missing or verification fails, quarantine the set and take a fresh backup of the stopped source. |
| Restore or purge output lost | Before first use, run [`check-restore`](#check) with the original targets and operation ID. | If publication cannot be verified, keep all targets isolated. [Restore](#restore) again only to fresh ones. |
| Session lost or commit uncertain | [Check each service](#storage), including additional databases and Redis facts. A primary error can follow another service’s successful commit. | Do not resume a partial restore or edit publication files. Reconcile external effects against the original dispatch keys. |
| Rollback requested | [Determine whether real writes reached the copy](#rollback). | If that is possible, reconcile both sides before choosing a cut. Never open both writer sets. |

<a id="interrupted-http"></a>

### Missing command results after a Host restart

For a restart on the same deployment, keep the original request and operation ID for each uncertain write. A closed connection or a count of successful HTTP responses cannot tell you which writes committed. Verify the deployment and storage identities, the new Host epoch and readiness of the authoritative source. Wait for the previous writer to be fenced and for outstanding commits to resolve. Follow the [fact service takeover procedure](f2-workspace.md) separately if enabled.

With fresh authorization, use [the Web API](web-v1.md) to query `GET /api/fons/v1/commands/example.transform.put/operations/{operation_id}`. Check the returned ID against your request. On success, check the result and revision and close that pending request. For several interrupted writes, inventory all IDs before resubmitting any of them. The browser can clear local drafts on a change of identity.

An authenticated `404 NOT_FOUND` for that ID only permits resubmission after confirming absence in the same authoritative store and checking that the original window, binding and authorization still apply. Reuse the exact ID and payload. A generic 404, expired window, changed binding, permission failure, uncertain commit or different restore branch needs separate review. Never create a new ID just to clear an uncertain result. See the [interruption exercise](../tests/f2/http_restart_linux_test.go) for the independent SQL checks used in the test environment.

[Ordered PostgreSQL replacements](f4-3.md) can share a physical commit. Once confirmation is lost, the Host can also block requests still in the queue. Responses with `COMMIT_UNKNOWN` can therefore cover both durable and absent writes. A peer's response says nothing about your own operation. The [reconciliation exercise](../internal/workspace/group_reconcile_test.go) checks both outcomes after reopening the primary, including one client that canceled during confirmation.

## Prepare the maintenance window

Build with Go 1.26.0. The new Host must include every feature in use. The recovery utility always includes both optional inventories. It runs locally, accepts no network requests and never executes the nominated source binary. On Windows use the same dedicated account to initialize, publish, serve, back up and restore the corresponding Web root. On Linux use the same owner and private directories. See the [account and shutdown checklist](f2-workspace.md#shutdown).

For a Windows service, stop the registered instance and use its exact `fons-service.exe` as `-host`. A separately built `fons-workspace.exe` has a different digest even at the same revision. Keep the deployment record and check the path against the SCM configuration. The offline tool verifies the operator-supplied file's Go package, feature tags and bytes. It cannot reconstruct which executable last ran. Use the same pinned copy when verifying and restoring. Supply the recovery key only to the offline tool.

```bash
go build -trimpath -tags fons_web,fons_data -o fons-workspace ./cmd/fons-workspace
go build -trimpath -tags fons_web,fons_data,fons_recovery -o fons-recovery ./cmd/fons-recovery
```

1. Use private local directories, separate service accounts or equivalent restrictions and a unique empty destination per attempt. Keep the old and new locations, recovery set and evidence separate. On Windows use a restricted ACL. Never copy an active SQLite main file by itself.
2. Freeze traffic and external dispatch. Resolve ambiguous SQL commits. Drain deliveries and finish pending retirement and control operations. Verify each source is ready and the Redis fact store, if used, is initialized. Stop the Host and isolate all participating databases from other clients, including monitoring tools. Keep old writers fenced through cutover.
3. Supply the original service references for backup. Use `FONS_PRIMARY` for PostgreSQL control, the registered `FONS_SOURCE_*` variables for additional stores and `FONS_FACTS` for facts. The discardable cache may be offline. Reserve a separate versioned 32-byte random secret with a key custodian. Make the 64 hex digits available as `FONS_RECOVERY_KEY` only to the offline command. Keep the version, digest and encrypted set in independently protected locations.

The examples use Bash variables for absolute paths and a non-secret key identifier. Use distinct operation IDs. The directories named by `bundle` and `target` must not exist. The explicit stop flag attests to operator isolation. A lock check cannot exclude an unmanaged external system.

<a id="verify"></a>

## Create and verify the set

Keep the recovery key ID, independently stored manifest pin and exact Host digest for each generation. Rotating the active key leaves earlier backups tied to their original versions. Retrieve the matching secret from separate custody for offline verification and for restore. If it is unavailable or authentication fails, stop before opening the target. Retain old versions for every supported restore point. The [F4.3 exercise](f4-3.md) checks both generations on fresh services, replays historical receipt lookups and checks the original rollback copy.

```bash
./fons-recovery backup -root "$source" -bundle "$bundle" -host "$old_host" \
  -key-id "$key_id" -operation cut.001 -writers-stopped -pin-out "$receipt_dir"
```

For `-pin-out`, choose a **new directory** under an existing, separately protected parent outside the workspace and bundle. The tool creates it and saves `manifest.sha256` before publishing the final [backup/v1 manifest](contracts/backup-v1.schema.json). Keep the receipt independently, ideally on a separate device. Its presence alone cannot establish success. Set `pin=$(cat "$receipt_dir/manifest.sha256")`. Compare the entire value including the `sha256:` prefix to `manifest_digest` if the response arrived. Stop on any discrepancy.

The export is optional. Without it, record the digest from a successful response independently. After a lost response run `verify` with the independently retained pin. If the pin is unavailable or verification fails, quarantine the attempt and make a new backup from the stopped deployment. Never derive the trusted digest from the bundle you are trying to verify.

```bash
./fons-recovery verify -bundle "$bundle" -key-id "$key_id" -pin "$pin" -host "$old_host"
```

Verification needs no service connections. It checks the exact file set, declared releases and file integrity, key version, sealed inventory and source snapshots. Supplying `-host` also checks the source executable. The utility reserves the workspace and all SQL writers during capture, uses SQLite online backup with WAL, and exports PostgreSQL table data in a bounded COPY archive. It rechecks the Redis image after all snapshots. The public manifest and verified Web code remain readable. The inventory and data are sealed independently with AES-256-GCM. Limits are 128 MiB per plaintext source, 2 MiB each for inventory and manifest, and two minutes per invocation. These are tool limits. Recovery time depends on the deployment.

<a id="restore"></a>

## Restore in isolation

Remap references in a separate environment to dedicated empty PostgreSQL databases and an empty standalone Redis fact service using the same versions and durability settings. Use a fresh cache. Never reuse the source endpoints. Keep the new instance private. PostgreSQL imports only table data under compiled migrations and checks the actual restored rows and control ledger. New stores must match the pinned ownership and history before rotation.

```bash
./fons-recovery restore -root "$target" -bundle "$bundle" -host "$old_host" \
  -key-id "$key_id" -pin "$pin" -operation restore.001 -writers-stopped
unset FONS_RECOVERY_KEY
```

If `pending_external` is positive, supply `-evidence FILE -evidence-pin sha256:…` on restore and repeat both flags on `check-restore`. A trusted operator queries the independent target using the original sending key. The separately approved UTF-8 JSON file has `schema_version` equal to `effect-receipts/v1`, `manifest_digest` equal to the trusted backup digest, and `receipts` sorted by task ID. Every entry contains `applied: true`, a non-secret `reference`, and `request` with `task_id`, decimal string `attempt`, `policy`, `target_ref`, `idempotency_key` and the bare 64-hex `request_digest` from the durable send. The step key has the form `storage.lineage.task_id.effect`. Use the original lineage. The full file is bounded at 4 MiB. See the [durable target test](../internal/workspace/recovery_external_test.go).

Every pending operation must have a matching confirmed positive receipt. The digest binds the evidence bytes. Its issuer remains a trust boundary. A missing response or an inconclusive lookup leaves the external outcome unknown and blocks restoration. Never retry a send with a new key or assume that SQL rollback reverses it. The standard workspace submits only its local counter task.

The tool writes `recovery.intent` before staging, switches to a new lineage, epoch and command windows, installs `fons.workspace/0002` on the copy and invalidates the counter grant. It commits additional SQL stores, the primary, then facts. It reopens the targets, verifies ownership, data and artifacts and publishes `workspace.json` last. A staged `recovery.json` alone cannot authorize startup. These independent commits have no distributed rollback. Keep an interrupted set isolated.

During readback, PostgreSQL may still list the backend that just confirmed a commit. The new connection waits up to one second for that backend alone to exit, within the existing command deadline. Any other client, a prepared transaction or loss of either reservation blocks readback. The tool never terminates another session. An occupied target still requires isolation and a fresh destination for another restore.

<a id="check"></a>

## Resolve a lost restore response

Keep all writers stopped. Before starting the copy even once, supply the same recovery key securely and use the **same** target service references, source Host, pin, operation ID and any evidence or purge parameters. Change only the subcommand.

```bash
./fons-recovery check-restore -root "$target" -bundle "$bundle" -host "$old_host" \
  -key-id "$key_id" -pin "$pin" -operation restore.001 -writers-stopped
unset FONS_RECOVERY_KEY
```

A successful check returns the original `restore` or `purge-copy` report. It verifies the backup first. It then checks the sealed `recovery.aes`, intent, report, bootstrap, restored ownership, complete SQL images, Web files and durable facts where present. It does not activate the Host, publish missing files, replay effects or grant permissions. An identical durable Redis restart is allowed during this check. A restart within the original restore stops publication.

If the check fails, do not cut over. Verify that the correct isolated services are reachable and repeat the check only after correcting access. Quarantine partial, damaged, changed or previously used targets. Use fresh destinations for another restore. A copy created before this tool added the seal cannot be reconciled by this command. If any traffic may have reached the copy, reconcile those effects separately before choosing a rollback point.

<a id="storage"></a>

## Diagnose a storage or session failure

When an SQLite workspace fails to open, leave traffic stopped. The Host releases the local lock on failure. Check the original directory, its permissions, free space and any competing process before retrying. An exhausted ownership term can also produce `INTERNAL` with `request.internal`. That error alone cannot diagnose the cause. If a read-only inspection confirms exhaustion, isolate that copy and use a verified recovery point with fresh ownership. Never decrement the term or overwrite an epoch by hand.

Keep `workspace.db` in its original private directory as a regular file with a single link. Stop file synchronizers and deployment jobs before the offline operation. Never point this name at another database. The utility checks the local path before taking the instance lock and checks the file identity again before completing publication. A changed file can invalidate the cut even if its current contents match.

When a request on a normally started original workspace returns `DEPENDENCY_BLOCKED` with `source.offline`, check the binding, additional source ID and state with `source.status`. A readable primary or a PostgreSQL server accepting connections does not establish source readiness. Resolve connection, lock or setup problems. Follow the [source procedures](f2-workspace.md) to pass the original `source_id` to `source.refresh`. Check for `ready`, the original storage identity, a new generation and the original binding. Read back the record and reconcile the original receipt before writing again. A copy with a recovery lineage refuses startup if a source is unready. Keep the copy isolated and follow the `check-restore` prerequisites above. Refresh cannot replace offline verification.

If a PostgreSQL connection cannot be established or the tool detects that a reserved session was lost, `NOT_READY` with `recovery.sql-session` requires a change before retry. Check the server, credentials, database identities and isolation. The tool never resumes an uncommitted transaction after reconnecting. An additional database may already have committed while the primary remains empty. Keep both isolated and use fresh target databases for the next restore. Once all SQL commits are confirmed, publishing still requires complete readback through new connections.

The utility checks each reserved session immediately before invoking `COMMIT`. If the server fails this check, fix the session failure before a new attempt. If the commit call returns an error, treat `COMMIT_UNKNOWN` with `workspace.commit` as an instruction to reconcile. A lost connection or a WAL write error alone cannot distinguish these cases. Check the entire set, including any earlier additional-database commit. Never infer that every target is empty from an error on the primary.

A timeout can happen while a PostgreSQL `COMMIT` or Redis `EXEC` is still on its way. The server may commit after the command has reported `COMMIT_UNKNOWN`. Keep the targets isolated even if the first inspection shows no rows. Wait for pending sessions to end, then check the additional databases, the primary and the fact service with independent connections. A committed transaction or receipt alone never permits cutover. Require successful `check-restore` on the unused publication. If publication is incomplete, quarantine the entire target set and restore into new destinations.

If `check-restore` cannot inspect restored facts, the failure `NOT_READY` with `recovery.restored-facts` can indicate a service outage. Check the destination and restore connectivity before repeating the same read-only check. Preserve the original backup, independent digest and unopened copy. The utility writes one JSON error to stderr and leaves stdout empty on this path.

The offline command hides paths, system errors and service details. Before final publication a recognized space, quota or file-size limit returns `RESOURCE_EXHAUSTED` with `recovery.storage-limit`. A device I/O failure or write protection can return `NOT_READY` with `recovery.io`. Correct the cause before a new attempt. Drivers can mask the cause, so `INTERNAL` remains possible. If a commit or final marker may already be visible, `COMMIT_UNKNOWN` takes precedence. Reconcile that outcome first.

1. Keep writers stopped and isolate every target used in that attempt. Record the operation ID, time, phase, public code and reason. Keep keys and connection strings out of diagnostic output.
2. Check directory ownership and access, free space, quotas, the service account’s per-file limit and database availability. On Linux, check `ulimit -f` in the launching shell or the service manager's configured limit. Allow room for temporary files, journals and the complete set.
3. A backup directory without `manifest.json` is incomplete. A target without `workspace.json` cannot start. Never fabricate a marker, copy it from another run or delete `recovery.intent` to bypass the guard. If publication or commit is uncertain, reconcile the trusted pin, the actual service state and the final files before proceeding.
4. After correcting the condition, run `verify` on the intact bundle with its independently retained pin. Use fresh directories and empty target services for another attempt. Keep the original deployment isolated until the cutover decision.

<a id="rollback"></a>

## Cut over or roll back

Start the new Host with `serve -root "$target"` without exposing it to traffic. Check `status`, `web.status`, `record.result`, `event.status` and `execution.status` where enabled. Review pending work. Use `task.grant` with the current revision and `task.resume` only for authorized blocked tasks. Inspect Redis with `facts.inspect` and `facts.review` and reconcile independently before `facts.open`. The previous Redis writer and old command windows cannot start new writes. Verify real client access and enable only one writer set.

Before reopening traffic, stop the isolated copy and restore the previous executable, root and original service references together if a rollback is needed. The old Host rejects the upgraded copy. After accepting new business writes, put both deployments into maintenance and reconcile changes before selecting a new cut. Simply starting the old copy would lose new facts.

Use local `record.cleanup` with `storage_identity` to release expired receipts under the Host clock. In a recovered workspace, `event.status` and `event.retire` accept an optional `source_namespace` from the verified report. Only the same physical source is eligible. The 24-hour window, batch limit and consumer confirmation still apply. Old stream floors and cumulative effect counts remain available. See the [decision](notes/implemented/architecture/2026-12-24-workspace-recovery.md) for boundaries.

## Remove example records from an isolated copy

Use `purge-copy` only with explicit administrative authority to remove every `example.transform` record in a new copy. Disable and ordinary restore preserve the data. Check the source Host, trusted manifest digest, `verified_databases[0].ref.storage_identity` and positive `records` count from `verify`. The sole primary must have no remaining command receipts after ordinary retention and `record.cleanup`. The utility never advances a clock to achieve eligibility.

Keep service isolation and all restore prerequisites. This action permits no additional stores, Web runtime, events, cache, facts, control operations, active tasks, schedules or external task steps. Only unrelated, successful local counter tasks may remain. Use a new root and, for PostgreSQL, a new empty database.

```bash
./fons-recovery purge-copy -root "$new_target" -bundle "$bundle" -host "$old_host" \
  -key-id "$key_id" -pin "$pin" -operation purge.001 -writers-stopped \
  -owner example.transform -storage "$storage_id" -expect-rows "$record_count"
unset FONS_RECOVERY_KEY
```

The report's `verified_databases` describes the source cut. Check `purged.removed` and `purged.removed_revisions` against the approved scope. The utility validates zero remaining records on a fresh connection and preserves migrations and other owners. The old deployment and backup still contain the original data. Follow a separate retention policy for those copies. See the [owner decision](notes/implemented/architecture/2026-12-24-owner-copy.md).
