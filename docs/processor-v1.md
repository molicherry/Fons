# processor/v1 wire profile

English | [简体中文](processor-v1.zh-CN.md)

The [native results](f2a-acceptance.md) support a frozen processor/v1 wire profile for the opt-in `fons_wasm` Host on Linux amd64 and Windows Server 2022 amd64. The [ABI profile](contracts/processor-v1.abi.json), [directional JSON Schema](contracts/processor-v1.schema.json) and [compatibility vectors](contracts/examples/processor-v1.vectors.json) define the wire boundary. The [example owner](f2a-processors.md) separately controls payloads, grants, plan types and persistence. Its release identifier covers the entire immutable bundle. The standalone compatibility fixture uses the compiled module digest for its synthetic release.

## Invoke a command

Build a wasm32 WASI Preview 1 command. Export `memory` and `_start() -> ()`. Define memory inside the module. The Host rejects an implicit start section, non-function imports, unknown modules or names and even a single mismatched argument or result type. The machine profile lists the 16 allowed WASI functions and four query functions. A guest can import a subset. The Host passes no directory, network socket, environment secret or database handle.

One compiled release can serve multiple calls. Each call gets a new anonymous instance. Read one `$defs/request` to EOF on stdin. Write one `$defs/response` to stdout with the same `invocation_id` and `abi`. Only a normal return or exit code zero can succeed. The Host discards stderr within its budget. A trap, timeout, cancellation, failed query or excess output invalidates the call, including a success already printed.

Use strict UTF-8 and unique case-sensitive field names. Reject unknown envelope fields, a second document, unpaired surrogates and depth greater than 64 with the root at depth zero. Only canonical integer literals in ±(2^53 − 1) are JSON numbers. Use decimal strings for int64, positive revision strings through 9223372036854775807 and standard padded base64 for binary fields. Check decoded lengths against the owner contract. The four-byte limit in the compatibility fixture belongs to that fixture.

A successful response requires `result`. Only a registered owner may accept a `plan`. A failure has `error` and excludes `result` and `plan`, even when null. The example accepts the error code `rejected` with a string message and absent or empty-object `details`. Public diagnostics use the Host's redacted message. The guest cannot assert a commit, retry policy or grant.

## Use the read-only imports

All parameters and results are i32. The module is `fons_query_v1`. Interpret addresses and sizes as unsigned wasm32 values. Interpret return codes and handles as signed.

| Function | Successful result |
| --- | --- |
| `query_open(ptr, len)` | Copies a `$defs/queryRequest` and executes it once. Returns a positive invocation-local handle for the immutable `$defs/queryResponse`. |
| `query_len(handle)` | Exact encoded response length in bytes. |
| `query_read(handle, ptr, capacity)` | Writes the entire response and returns the byte count. A short buffer receives no bytes. A retry uses the same result. |
| `query_close(handle)` | Returns zero. Releases the bytes and retains the Host's dependencies and cumulative accounting. |

The transport uses `-1` for invalid memory or request, including a request over 4096 bytes, `-2` for a short buffer, `-3` for an invalid, foreign or closed handle, `-4` for an exceeded attempt, handle or response budget, `-5` for cancellation and `-6` for Host failure. A denied query, missing authorized record or owner conflict can return a readable error with `FORBIDDEN`, `NOT_FOUND` or `CONFLICT`. The Host rejects the enclosing write even if the guest ignores that error. Authorization runs before any lookup that could disclose existence.

## Verify compatibility

The wire ceilings are 8 MiB of module bytes, 512 memory pages of 64 KiB, 64 KiB each for stdin and stdout, 8 KiB stderr, eight query attempts, four open handles and 64 KiB of cumulative query responses. [Host scheduling and deadlines](../tests/f2a/budgets.json) are separate operational limits.

With Go 1.26.0, run `go test -count=1 -tags fons_wasm ./internal/plugin/wasm -run TestProcessorV1` and the [native verifiers](f2a-processors.md#wire-compatibility). The [standalone guest](../examples/processors/compat/main.go) uses the standard library and no Host types. The test pins the raw profile SHA-256 and checks its referenced files, complete import signatures, budgets and observed behavior. An incompatible change needs a new ABI identifier and its own vectors. Public SDKs, installers, distribution and ARM64 require separate qualification.

The [Host compiler](../internal/plugin/wasm/initialization.go) may combine static active data segments after validating the original module and checking its imports. It preserves the code, data write order and initial memory bytes. Modules with observable data indices, passive segments, unsupported offsets or large sparse images use their original representation. The Host independently validates the transient input. Disk artifacts, exports and pinned digests stay unchanged.

The tagged Host can [reuse storage](../internal/plugin/wasm/memory.go) for guests starting with 2 to 4 MiB and allowed at least 4 MiB. Every guest receives its own zero-filled memory before initialization. The Host waits for the invocation to return after module closure, clears the entire 4 MiB block, then permits reuse. It retains at most four such blocks until the last compiled program retires. Larger allocations are discarded on return. No guest instance, handle or permission survives.
