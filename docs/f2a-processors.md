# F2a local processing plugins

English | [简体中文](f2a-processors.zh-CN.md)

The optional [Linux and Windows amd64 build](f2a-acceptance.md) lets the owner of `example.transform.put@1.0.0` delegate text processing to one provider or an ordered pipeline. Each command still commits one owner-controlled mutation and its receipt together in SQLite. The [default F1 build](f1-headless.md) runs the built-in Go provider and has no linked Wasm runtime, processor tables, plugin directory or background scheduler.

Use a new store for the demo. F1 pins the exact executable. The first normal `start --processors` upgrades schema 1 to 2 in place and moves the old binding to position zero. Schema 2 requires the matching tagged binary and `--processors`. For an existing deployment, [capture a coordinated backup and rehearse upgrade and rollback](f2a-recovery.md) in a fresh location first.

## Run two independently built processors

Use Go 1.26.0 and Python 3 from the repository root. Python builds the example bundles outside the Host. Use a fresh `var/f2a-demo` directory. In the first terminal, leave the Host running in the foreground.

```sh
mkdir -p bin var
mkdir -m 700 var/f2a-demo
GOTOOLCHAIN=local go build -tags fons_wasm -o bin/fons-wasm ./cmd/fons
bin/fons-wasm --config var/f2a-demo/app.json init --app-id demo --database sqlite --location app.sqlite
bin/fons-wasm --config var/f2a-demo/app.json start --processors
```

In a second terminal, build and install the two examples. The trusted local builder prints one install request with an absolute path and a release pin. The builder uses `-trimpath -buildvcs=false` to keep the checkout path and Git revision out of the guest. A toolchain or source change can still produce a new pin. Previously approved bytes retain their original release identity. For externally supplied bundles, verify the approved pin independently. The management socket requires the existing local deployment identity.

```sh
run_fons_demo() {
  bin/fons-wasm --json --config var/f2a-demo/app.json "$@"
}
for step in trim wrap
do
  python3 scripts/build-processor.py "$step" "var/f2a-demo/$step" > "var/f2a-demo/$step.json"
  run_fons_demo plugin apply --input "var/f2a-demo/$step.json"
  python3 - "var/f2a-demo/$step.json" <<'PY' | run_fons_demo plugin apply --input -
import json, sys
p = json.load(open(sys.argv[1]))
print(json.dumps(dict(action="activate", operation_id="activate-" + p["plugin_id"],
                      plugin_id=p["plugin_id"], release=p["release"], expected_revision="1")))
PY
done
run_fons_demo plugin apply --input - <<'JSON'
{"operation_id":"bind-demo","action":"bind","mode":"pipeline","providers":["example.trim","example.wrap"],"expected_revision":"1"}
JSON
run_fons_demo plugin status
```

The order matters. Trimming before wrapping gives `[ab中]` at revision `"1"`. Reversing the providers would keep spaces inside the brackets. Repeating the invocation with the same ID and input reads the original receipt.

```sh
printf '%s\n' '{"record_id":"A","expected_revision":"0","text":"  ab中  "}' > var/f2a-demo/input.json
run_fons_demo command new-id --command example.transform.put --contract-version 1.0.0 \
  --input var/f2a-demo/input.json > var/f2a-demo/id.json
operation=$(python3 -c 'import json; print(json.load(open("var/f2a-demo/id.json"))["result"]["operation_id"])')
run_fons_demo command invoke --command example.transform.put --contract-version 1.0.0 \
  --input var/f2a-demo/input.json --operation-id "$operation"
```

## Grant a query and revoke it

A manifest can declare a query requirement. Installation creates a disabled selection, empty configuration and zero grants. Selection, configuration, grants and binding each start at revision `"1"` and advance separately. Read the current decimal strings from `plugin status` before changing them. A stale expected revision returns `CONFLICT`.

Continue in the second terminal. With the target grant, the lookup processor reads A and appends the new input to produce `[ab中]+` at revision `"2"`. Then revoke the grant, check the blocked chain, explicitly restore the built-in provider and stop the Host.

```sh
python3 scripts/build-processor.py lookup var/f2a-demo/lookup > var/f2a-demo/lookup.json
run_fons_demo plugin apply --input var/f2a-demo/lookup.json
run_fons_demo plugin apply --input - <<'JSON'
{"operation_id":"grant-a","action":"grant","plugin_id":"example.lookup","expected_revision":"1","grants":[{"query_id":"example.transform.get","contract_version":"1.0.0","scope_policy_id":"target","scope_params":{}}]}
JSON
python3 - <<'PY' | run_fons_demo plugin apply --input -
import json
p = json.load(open("var/f2a-demo/lookup.json"))
print(json.dumps(dict(action="activate", operation_id="activate-lookup",
                      plugin_id=p["plugin_id"], release=p["release"], expected_revision="1")))
PY
run_fons_demo plugin apply --input - <<'JSON'
{"operation_id":"bind-lookup","action":"bind","mode":"single","providers":["example.lookup"],"expected_revision":"2"}
JSON
printf '%s\n' '{"record_id":"A","expected_revision":"1","text":"+"}' > var/f2a-demo/update.json
run_fons_demo command new-id --command example.transform.put --contract-version 1.0.0 \
  --input var/f2a-demo/update.json > var/f2a-demo/update-id.json
update=$(python3 -c 'import json; print(json.load(open("var/f2a-demo/update-id.json"))["result"]["operation_id"])')
run_fons_demo command invoke --command example.transform.put --contract-version 1.0.0 \
  --input var/f2a-demo/update.json --operation-id "$update"
run_fons_demo plugin apply --input - <<'JSON'
{"operation_id":"revoke-a","action":"grant","plugin_id":"example.lookup","expected_revision":"2","grants":[]}
JSON
run_fons_demo plugin status
run_fons_demo plugin apply --input - <<'JSON'
{"operation_id":"restore-builtin","action":"bind","mode":"single","providers":["builtin.ascii"],"expected_revision":"3"}
JSON
run_fons_demo stop --timeout-ms 5000
```

With the grant revoked, `plugin status` returns `ready=false` and `status` reports `processors_ready=false`. New calls through that binding fail with `FORBIDDEN`. Management remains available. A disabled, missing or damaged provider blocks its chain with `DEPENDENCY_BLOCKED`. The Host never silently skips a step.

| Action | Additional fields beyond `action` and `operation_id` | Effect |
| --- | --- | --- |
| `install` | `plugin_id`, absolute `directory`, `release` | Register immutable local bytes, keeping any current selection |
| `activate` | `plugin_id`, `release`, `expected_revision` | Prepare and select this release with the existing grants and config |
| `upgrade` | `plugin_id`, `from_release`, `release`, `expected_revision` | Check the active pin, prepare the new release and record both pins |
| `rollback` | Same as `upgrade` plus `upgrade_operation_id` | Reverse a successful upgrade under current authorization |
| `disable` | `plugin_id`, `expected_revision` | Stop admitting this provider and drain active instances |
| `configure` | `plugin_id`, `config`, `expected_revision` | Replace the config, e.g. `{"value":"B"}` for a fixed lookup key |
| `grant` | `plugin_id`, `grants`, `expected_revision` | Replace the approved query scope, with `[]` revoking it |
| `bind` | `mode`, `providers`, `expected_revision` | Select `single` or an ordered, nonempty `pipeline` without duplicates |

Each operation ID is reusable only for the same request. Use `operation get --operation-id ID` after a lost response. An operation may be staged, durably selected, or actually effective. A failed operation returns a nonzero CLI exit even when the status lookup itself succeeds. Unconfirmed control commits block admission until a fresh Host reconciles the durable choice. With the same executable, `start --processors --recovery` permits diagnostics, disabling, revoking and rebinding to the built-in provider without starting guests. Stop and restart normally to serve commands.

After an activation timeout or lost reply, [reconcile the operation, current selection and binding](f2a-recovery.md#activation-recovery) before proceeding.

## Execution and authorization

- The [owner](../examples/headless/processor.go) projects only record ID and decimal revision into the snapshot. Each step receives an object with one `text` string and must return the same shape within 1,024 UTF-8 bytes. The optional config `value` is at most 255 UTF-8 bytes. The last provider alone may propose `example.transform-plan/v1` for the exact target, revision and final text. Only the owner writes.
- The sole read contract is `example.transform.get@1.0.0`. The owner accepts `target` with `{}` or `records` with e.g. `{"record_ids":["A","B"]}`, up to 32 distinct IDs. The Host intersects the declaration, current grant, owner rules and caller policy at each new read. The CLI uses the local deployment policy. The tests inject a restricted caller without adding a user directory.
- The Host captures actual reads independently of guest output. It rechecks the binding order, selected releases, generations, revisions, caller policy and dependencies before committing. A change invalidates an old plan even when values later match again. Guest execution holds no write transaction or commit gate. An admitted transaction can finish before revocation takes effect.
- Local bundles use `plugin.json`, `integrity.json`, `processor.wasm` and registered schemas under `contracts/`. The release is `sha256:` plus the digest of the original integrity bytes. The private `<database>.plugins` tree is synced before registration. Orphans count toward the 32-release limit and never become active by discovery. There is no online garbage collector or public distribution trust service.

## What the tests cover

| Scope | Checked behavior |
| --- | --- |
| A03, A04 | [SQLite and a real guest](../internal/plugin/manager_test.go) verify denial in both directions. A change to a read-only dependency prevents a stale write even after the guest has closed its handle. |
| A05 | [Interrupted control operations](../internal/plugin/transition_test.go) preserve the last durable step. Tests hold an admitted transaction before COMMIT and an uncommitted plan before the gate, then exercise revocation. |
| A06 | [Real Go/WASI conformance tests](../internal/plugin/wasm/conformance_test.go) cover invalid responses, nonzero exits, ignored denials, buffer bounds, handle lifetime, query quotas, deadline and import checks. The [scheduler tests](../internal/plugin/wasm/runtime_test.go) fill the queue, cancel waiters and check slot recovery. |
| A07 | [Publication tests](../internal/plugin/crash_test.go) kill a test process after durable publication, operation staging and release registration. [Artifact validation](../internal/plugin/artifact/artifact_test.go) covers pins, metadata, extra files, links and tampering. |
| A11 | [Recovery tests](../tests/f2a/recovery.py) check that a single snapshot retains the exact set of registered releases and command receipts. [Upgrade and rollback](f2a-recovery.md) use new destinations and pinned releases. |
| Integration | [Local Host checks](../tests/f2a/native.py) compare CLI/RPC results with read-only SQLite queries and exercise two competing binding updates, module state changes, replacement, recovery and receipt replay. |

## Default footprint and latency

The [current amd64 reports](f2a-acceptance.md) include recovery support. The figures below capture earlier milestones before the backup changes.

The [Linux amd64 comparison](evidence/f2a/default-comparison-20261223.json) used the same Go client with 1 KiB text, eight workers, ten warmups and 200 timed commands per Host. Each of the six possible build orders ran twice. The table gives medians across twelve fresh Hosts per build. All runs had zero errors and matching record and receipt counts.

| Default build | p95 | p99 | Commands/s | Peak RSS (KiB) |
| --- | ---: | ---: | ---: | ---: |
| Before the fixes, `cc58891` | 20.48 ms | 54.31 ms | 873 | 18,618 |
| Both F1 fixes, `2a26528` | 9.98 ms | 12.39 ms | 1,337 | 18,700 |
| With F2a available at build time, no tag | 9.81 ms | 12.59 ms | 1,286 | 18,676 |

All three link the same 151 packages. Adding the optional build path increased the stripped default binary by 12 KiB relative to `2a26528`. The root module pins wazero for the tagged build. The ordinary build uses neither wazero nor the plugin packages.

In [additional diagnostics](evidence/f2a/default-saturation-20261223.json), the untagged F2a build completed all 4,096 measured commands at each of 16 and 32 workers. Its median p99 was 21.25 ms and 64.62 ms respectively. At 32 workers the original build had 116 disconnects. The highest single-run p99 at 32 was 207.61 ms on that untagged build. The shared machine varies, and these measurements are local regressions only.

## Wire compatibility

[processor/v1](processor-v1.md) describes the wire profile and its scope. Before running either F2a verifier, install the existing test dependency with `python3 -m pip install -r prototypes/f0/requirements.txt` in a virtual environment. On Windows use `python`. Run `python3 -B tests/f2a/abi.py` to check the four message directions independently of the Host. Both native verifiers also build the standalone Go/WASI guest and check its execution against the same vectors.

For repeated measurements pass `--budget-runs 3` to either verifier. Each run starts three fresh Hosts with the original workload. Every run must pass. The report stores the first in `performance` and the rest in `repeat_performance`. Windows additionally reports the p95 and maximum elapsed time for pipe connection, writing and waiting for the reply. Those phases share the three-second command deadline. The verifier never retries a submitted command.

Both verifiers also measure [direct calls](../internal/plugin/wasm/cost_test.go) without SQLite or the control channel. Each of `go1`, `go3`, `wasm1` and `wasm3` runs in its own test process. The suffix counts stages. The [business functions](../internal/plugin/wasm/testdata/cost/work.go) are compiled for both targets. For example, run `go test -tags fons_wasm,fons_cost -count=1 -v -run '^TestProcessorV1Costs$/^wasm3$' ./internal/plugin/wasm` to inspect the three-stage samples. Use the verifier to check all combinations and thresholds. The `fons_cost` tag is only for tests.

## Native Windows acceptance

The optional Windows amd64 build uses local NTFS, private account and SYSTEM access, explicit flushing and same-volume no-replace directory moves. [The native workflow](../.github/workflows/f2a-processors.yml) provisions a throwaway ordinary account and a second volume for the negative cases. It runs the default checks and `npm run verify:f2a:windows -- --out PATH` with Go 1.26.0, Python 3.12 and Node 24. The runner blocks on the wrong platform or missing fixtures. The [native report](evidence/f2a/amd64-20261223/windows.json) records the tested scope. Process termination tests do not establish physical power-loss behavior.

For the Windows processor performance comparison the workflow selects `--runner-data` before the run. F2a and F3 place only the measured Host stores on the same separate, fixed NTFS runner volume. The [paired probe](../tests/f2a/volumes.py) reuses both workloads on both volumes outside acceptance. Local runs retain their original placement without the option. See [the storage decision](notes/implemented/testing/2026-12-26-windows-writes.md).

## Verification and boundaries

`npm run verify:f2a -- --go /path/to/go --out /tmp/fons-f2a-evidence` needs a new or empty output directory and a working race toolchain. It runs vet and race tests, inspects the two dependency graphs, builds the executables and exercises real processes, WASI commands and SQLite. The independent Python client uses the [unchanged F1 workload](../tests/f1/budgets.json) for built-in, one Wasm and three Wasm stages. Cold activation is measured separately. The [Linux report](evidence/f2a/amd64-20261223/linux.json) includes test counts, source and log digests, pins, percentiles, throughput, peak RSS and durable counts. Use `npm run verify:f1` for the separate default-build checks.

[Resource limits](../tests/f2a/budgets.json) include eight providers, four simultaneous calls globally, two per prepared program, eight waiting calls, 1.5 seconds per call including waiting and 32 MiB of linear memory per fresh instance. Each invocation allows eight query attempts, four open handles and 64 KiB of cumulative query responses. The [runtime](../internal/plugin/wasm/runtime.go) checks exact import signatures. The [query bridge](../internal/plugin/wasm/queries.go) exposes `query_open`, `query_len`, `query_read` and `query_close`. No directories, environment secrets or network listeners are passed to the guest.

After a confirmed disable, the optional Host can retain one idle [compiled image](../internal/plugin/wasm/image.go) while another provider is loaded. It occupies one of the existing nine program slots. Reactivation loads and checks the release, selection and authority again. Only identical release and module digests can reuse that code. The old generation stays retired. Every call still starts a new guest with its own memory and handles. A busy program retires normally. A different compile request or the last program closing releases the saved image. Nothing is shared across Hosts or persisted to disk.

The Linux runner also repeats the original Go-client workload seven times on the default Host. Keep its percentiles separate from the Python-client comparison. The [default regression](evidence/f2a/default-regression-20261223.json) and [source digests](evidence/f2a/sources-20261223.json) identify the code used for the comparison above. The [subsequent build verification](evidence/f2a/pinned-linux-amd64-20261223.json) and [updated sources](evidence/f2a/pinned-sources-20261223.json) cover reproducible guest builds. These early measurements precede coordinated recovery. Use the [amd64 results](f2a-acceptance.md) for the current pins, default footprint and comparison with earlier binaries.

The tested subset of [A03–A07, A11 and A12](acceptance-spec.md) covers the example owner and trusted local installation. The wire freeze applies to the two tested amd64 targets. The [broader design](detailed-design/plugins.md) still needs ARM64, distribution and multi-source recovery. Remote identities, UI plugins, plugin migrations, cross-source writes and public SDKs remain outside this profile.
