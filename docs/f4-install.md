# F4.2 • Install and recover one application

English | [简体中文](f4-install.zh-CN.md)

Use the standalone `fons-install` from the [private amd64 kit](f4-quick.md) on a trusted local machine. The Windows executable ends in `.exe`. No compiler, Node, package registry, background service or elevation is required. Keep the installer outside the managed root. The default framework CLI is unchanged.

## Authorization and storage

Verify the kit and application ZIP from independent trusted digests before executing anything. The installer runs trusted application code with the operator's privileges during checks. The hash binds bytes. It grants no trust in the producer. Only install applications you trust. Keep unrelated secrets out of the process environment.

Choose an existing trusted parent on a local disk. Start with a new root. Use the same account throughout, a private owner-only directory on Linux and a fixed NTFS volume with owner and SYSTEM access on Windows. Avoid junctions, linked files, shared folders and in-place edits. Keep a separate closed backup of the whole root, installer, application ZIPs and their trusted digests before maintenance. Never copy a running database in isolation.

## Normal operation

Use the [developer kit](f4-tools.md) to produce app ZIPs or use `applications/` from the runtime kit. Replace `DIR`, `R1.zip`, `R2.zip` and the lowercase digest placeholders. Read `selection` from the most recent success or `status` for each `CURRENT`. It changes on each switch and removal. It differs from the application revision and from business record versions.

```text
fons-install install --root DIR --package R1.zip --sha256 SHA1
fons-install status --root DIR
fons-install run --root DIR
fons-install upgrade --root DIR --expect CURRENT --package R2.zip --sha256 SHA2
fons-install status --root DIR
fons-install rollback --root DIR --expect CURRENT
fons-install uninstall --root DIR --expect CURRENT
fons-install install --root DIR --expect CURRENT --package R1.zip --sha256 SHA1
```

`run` owns the foreground process and its stdin/stdout. Supply the application's credentials through a private launcher. End stdin and wait for shutdown before maintenance. Never run an executable from `slots` directly. The launcher and its child hold the same maintenance lock. A second launcher, even a status probe, must wait until the first exits. The CLI reports contention and exits. It does not queue the request. The stored database also has a Host sidecar lock. Never unlink a lock.

For applications with command modes, append `--` and the application arguments to `run`. The installer inserts an end-of-options marker after its own flags. Only application arguments after that separator reach the command mode. Standard templates reject extra arguments.

Keep operator settings in `config.json`. The starter accepts `{"max_line_bytes":65536}` with limits 1,024 through 65,536. Preserve private permissions and use UTF-8 without BOM. Settings remain outside the generations and survive removal. Back them up separately if changing their format.

## Switch and recovery

- Install checks the independent SHA-256, closed file list, file hashes, target and program identity. The new root becomes visible after two successful startup probes. No managed service is left running.
- Upgrade requires the same project, module, SDK and template, exactly one higher revision and a different executable. It copies the stopped SQLite database, companions and Web store to a new slot. It verifies the copy, supplies the old executable pin, checks the restart without that pin, flushes and switches `state.json`. An edited contribution advances its own activation revision. The old files stay intact.
- Rollback creates another generation from the previous program and its sealed data. When `data_changed` is true, even a read-only opening may have advanced Host metadata. Compare retained and current business events, close the app, back up the new state and document a replay or reconciliation plan. Then, only when authorized, run `fons-install rollback --root DIR --expect CURRENT --reconciled DATA_SHA256 --reference TICKET`. Use the exact current `data_sha256` and a short non-secret tracking ID. This retains the newer copy, records the reference and **does not merge writes**. Verify all reconciled records after the switch.
- Uninstall records an inactive selection before removing managed program files across published slots. It keeps the ledger of selections, data copies and configuration. If `cleanup_pending` is true, repeat uninstall with the latest selection. Reinstallation needs the removed package's exact hash and a fresh selection. It starts with a copy of the retained data. There is no purge command.
- After a timeout or an interrupted switch, run `status` before retrying. The selected generation is authoritative. Never select a directory by timestamp. `unselected` counts unreferenced directories in `slots`. Interrupted staging can also leave a sibling `.fons-*` or `.state-*` file. Keep such files apart for offline inspection. They are never automatically executed or promoted. A missing or corrupt selection, program or snapshot requires a known-good closed backup. Do not edit the selector.

The RC bounds each package to 64 MiB, each program to 48 MiB and each data copy to 256 MiB and 2,048 entries. Keep enough space for all retained copies and migrate offline before reaching 64 generations. These are installer limits. The review covers process interruption. Physical disk loss, power failure, external databases, multi-host HA and ARM64 remain outside this trial. See [production requirements](f4-production.md).
