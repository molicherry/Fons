# Back up, upgrade and roll back F2a

English | [简体中文](f2a-recovery.zh-CN.md)

Choose the operation by what must change.

| Goal | Command | Effect |
| --- | --- | --- |
| Switch one running processor | `plugin apply` with `upgrade` or `rollback` | Keeps current records, grants, configuration and binding. Advances the selection revision. |
| Recover with the same executable | `database restore` | Creates a fresh copy of the captured state at its original schema and binary pin. |
| Adopt the tagged executable | `database upgrade` | Creates a schema 2 copy for this binary from a compatible schema 1 or 2 snapshot. |
| Return to a pre-upgrade recovery point | `database rollback` | Creates a copy for the exact earlier executable and schema. Later writes and revocations are outside that recovery point. |

To exercise an older schema 2 deployment in the [native verifier](f2a-processors.md#wire-compatibility), append `--previous PATH --previous-pin sha256:HEX`. Supply a trusted tagged executable and its independently known digest. The test starts that program in a temporary directory, captures a real receipt, upgrades and rolls back into two separate locations, then checks the receipt and a new write on each copy.

The [native acceptance results](f2a-acceptance.md) cover Linux amd64 and Windows Server 2022 amd64, including real previous executables. A separate [Linux interruption drill](evidence/f2a/amd64-20261223/publication-linux.json) records the files visible at five publication boundaries.

<a id="activation-recovery"></a>

## Activation timeout or lost reply

Keep the original `plugin apply` request and `operation_id`. These two read-only checks refer to the first activation of `example.trim` in the [two-processor example](f2a-processors.md). Use the original binary, configuration and operation ID for your deployment. Pause further binding or switching until you reconcile the outcome.

```sh
op=activate-example.trim
query_rc=0
bin/fons-wasm --json --config var/f2a-demo/app.json operation get --operation-id "$op" || query_rc=$?
printf 'operation get exit code %s\n' "$query_rc"
bin/fons-wasm --json --config var/f2a-demo/app.json plugin status
```

Check `ok` on the query response first. A successful lookup can exit nonzero because the CLI also reports failure of the original operation. Check `result.operation_id`, `kind`, `expected_revision`, `state`, `step` and `effective`. In `plugin status`, compare the selection revision and release digest in `plugins`, the runtime state in `observations` and the order in `binding.providers`. Activation and binding are separate operations.

| Observation | Next action |
| --- | --- |
| `succeeded` with `effective=true` | Treat the operation as complete. Confirm current selection and readiness. Subsequent changes may have taken effect. |
| `failed / desired-not-applied` with `effective=false` | Replaying the same request and ID returns that terminal outcome. Changing the request under the same ID causes a conflict. Check that the previous selection and binding remain usable and address the cause of the timeout. If activation is still needed, submit with the current selection revision and a new operation ID. |
| Still staged, `desired-committed`, a failed lookup, or state inconsistent with selection | Keep the original ID and artifacts. Let any ongoing operation finish and check again. If `needs_restart=true`, restart the Host with the same program and configuration to reconcile persisted state. Recheck both the operation and plugin status before proceeding. |

Initial compilation time can differ from regular application latency. `DEADLINE_EXCEEDED` or a lost connection alone cannot tell you whether the selection committed. If the service remains unavailable after restart, check [processor recovery mode](f2a-processors.md). Preserve the original database for reconciliation.

## Switch one processor online

After installing and activating the two [demo processors](f2a-processors.md), keep the Host running. Read `plugin status` first. These commands assume the original wrap selection is enabled at revision `"2"`. Both versions may carry the same version label.

```sh
python3 scripts/build-processor.py lower var/f2a-demo/v2 --id example.wrap > var/f2a-demo/v2.json
run_fons_demo plugin apply --input var/f2a-demo/v2.json
l1=$(python3 -c 'import json; print(json.load(open("var/f2a-demo/wrap.json"))["release"])')
l2=$(python3 -c 'import json; print(json.load(open("var/f2a-demo/v2.json"))["release"])')
run_fons_demo plugin apply --input - <<JSON
{"action":"upgrade","operation_id":"up-wrap","plugin_id":"example.wrap","from_release":"$l1","release":"$l2","expected_revision":"2"}
JSON
run_fons_demo plugin apply --input - <<JSON
{"action":"rollback","operation_id":"back-wrap","plugin_id":"example.wrap","from_release":"$l2","release":"$l1","expected_revision":"3","upgrade_operation_id":"up-wrap"}
JSON
```

The older release must still be readable at upgrade time. The target is prepared with the current configuration and grants outside the commit gate. Rollback requires the exact reverse pins of a successful upgrade for the same plugin. A stale revision, missing release, invalid code, incompatible configuration or missing grant prevents publication. Reusing the same operation ID with the same request returns its recorded outcome. If the result is uncertain, query `operation get` and reconcile on restart. There is no implicit fallback. Previously admitted plans cannot commit through a release change even if it is later reversed.

## Copy a complete recovery point offline

Stop the foreground Host and wait for exit. Stop all other writers to this store and artifact tree, including any tools that bypass the Host lock. Use private local directories. Keep the actual executable and an independently trusted record of the manifest pin. The bundle contains application data and authorization state. Digests check integrity and do not authenticate the publisher.

For a same-binary restore of the demo use the following **alternative** to a Host upgrade. The output directory must be new or empty. The new configuration, SQLite file, sidecars and artifact directory must be unused.

```sh
run_fons_demo database backup --out var/demo-copy --operation-id demo-copy > var/demo-copy.json
pin=$(python3 -c 'import json; print(json.load(open("var/demo-copy.json"))["result"]["manifest_pin"])')
bin/fons-wasm --json --config var/copy/app.json database restore \
  --bundle var/demo-copy --location app.sqlite --manifest-pin "$pin"
```

The tagged Host recognizes the original `fons-backup/v1` format for schema 1 and emits `fons-backup/v2` for schema 2. Both are local single-store formats. The [general multi-source design](contracts/backup-v1.schema.json) is separate. A v2 bundle contains exactly the following entries.

- `database.sqlite` includes committed WAL data, the migration ledger, durable choices, configuration, grants, operations, records and receipts. The database limit is 64 MiB.
- `artifacts/<digest>/` contains every registered release, including disabled and retained versions. The root exists even with zero releases. Only the 64 lowercase hex digits are used for paths. The maximum is 32 releases, each bounded by the [processor limits](../tests/f2a/budgets.json). Live orphans and temporary files are excluded.
- `manifest.json` is published last. It pins the executable, exact schema checksums, raw database SHA-256 and a `processors` index with source ownership, binding revision, record, receipt and pending operation counts, and sorted release pins. Each release digest covers the original integrity file and transitively the exact member files. `required_by` is `enabled`, `disabled` or `retained`.

Missing or extra files, links, digest mismatches, invalid bindings, mismatched schema or unrecognized keys stop preflight. Restore stages the database privately, creates a new owner lineage, host epoch and retry window, retains dataset identity and durable operation evidence, and clears volatile observations. It publishes the verified artifact tree, then SQLite, then configuration, each without replacement. Multi-file publication can be interrupted. A bundle without its manifest is incomplete. After a failure or `COMMIT_UNKNOWN`, inspect the existing names, preserve the evidence and retry into a fresh location. Never overlay a partial destination.

### Inspect an interrupted operation

| Visible state | Safe next step |
| --- | --- |
| Backup database or artifacts without `manifest.json` | Keep the partial directory out of restore jobs. Take a new backup in an empty location. |
| Restored artifact tree alone, or tree and database without configuration | Leave the partial destination stopped. Retry with fresh paths using the same trusted checkpoint. |
| All files present but no CLI acknowledgement | Keep the original Host stopped. Check pins, identity, bindings and existing receipts before choosing a copy. Missing acknowledgement can follow successful publication. |
| Upgrade blocked by pending operations | Reconcile the original deployment using its matching executable, stop it, then take and pin a fresh checkpoint. Keep the earlier checkpoint intact. |

## Change the Host release offline

Use a different tagged build for `bin/fons-wasm-next`. The demo uses a stripped, path-independent build to make the second executable distinct. Use the reviewed target executable for a production upgrade. Rebuilding identical bytes keeps the old pin and a schema 2 upgrade to itself returns `CONFLICT`. The new tool can capture earlier installations that lack coordinated backup. `--from-release` must match the recorded selection. Without it, backup requires the current executable. On Windows obtain pins with `Get-FileHash -Algorithm SHA256`, use lowercase hex prefixed with `sha256:` and pass the same CLI flags.

```sh
old="sha256:$(sha256sum bin/fons-wasm | cut -d' ' -f1)"
tool=bin/fons-wasm-next
GOTOOLCHAIN=local go build -tags fons_wasm -trimpath -buildvcs=false -ldflags='-s -w' -o "$tool" ./cmd/fons
"$tool" --json --config var/f2a-demo/app.json database backup \
  --from-release "$old" --out var/checkpoint --operation-id before-upgrade \
  > var/capture.json
pin=$(python3 -c 'import json; print(json.load(open("var/capture.json"))["result"]["manifest_pin"])')
"$tool" --json --config var/new/app.json database upgrade \
  --bundle var/checkpoint --location app.sqlite --from-release "$old" --manifest-pin "$pin"
"$tool" --json --config var/previous/app.json database rollback \
  --bundle var/checkpoint --location app.sqlite --to-release "$old" --manifest-pin "$pin"
```

Both changes require a trusted `--manifest-pin`. Upgrade validates installed releases, compiles enabled code without calling guests, rejects pending operations and runs the normal migrations against a private copy. It advances the module revision when the executable changes. Rollback preserves the backup's release selection. It never runs reverse DDL or merges later changes.

**Start only one copy.** Check `builtin_release`, `framework_schema`, `storage_identity`, the new `host_epoch`, `artifacts` and `pending_operations` in the report. Review any later revocations and reconcile differences before opening business access. Use the matching binary and `start --processors --recovery` for a schema 2 management-only check, then stop it and start normally with `--processors`. For schema 1 use the original F1 binary without that flag. Verify the binding order, status, business facts and retained receipts. An unused ID from the previous retry window cannot create a new effect. An existing receipt still requires current access. An isolated copy cannot fence an independently running original.

[Host tests](../tests/f2a/recovery.py), [snapshot tests](../internal/app/processors_backup_test.go) and [switch tests](../internal/plugin/switch_test.go) exercise this subset of A05, A07 and A11. Multi-source recovery, external effects, key escrow, online cleanup and downgrade of a live schema are outside this scope.
