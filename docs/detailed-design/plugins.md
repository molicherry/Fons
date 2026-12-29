# Fons Processing Plugin and Artifact Detailed Design

English | [简体中文](plugins.zh-CN.md)

The [runnable Linux and Windows amd64 profile](../f2a-processors.md) identifies the implemented subset, including its owner contracts, allowed imports and resource limits. This document continues to describe the broader design.

The [Web workspace](../f2-workspace.md) reuses the local, no-follow publication primitives. Its flat release profile has its own integrity graph and lifecycle, governed by [Web SDK v1](../web-v1.md). One runtime is pinned per workspace. The current release, disabled selection and compatibility window survive restart. Local retirement removes eligible database references before a separately gated file sweep.

| Item | Content |
| --- | --- |
| Document ID | FONS-DD-PLUGINS |
| Version / date | 0.2 / 2026-12-23 |
| Status | The [processor/v1 wire profile](../processor-v1.md) is frozen for the tested amd64 targets. The broader design remains a draft. |
| Scope | F2a; the common artifact provisions also constrain F2b |
| Governing constraints | [Overall design](../design.md) §5/6/8/9/10; [architecture constraints](../architecture-constraints.md) AR02–AR11 |

This document defines observable contracts among the installer, runtime Host, processing plugin SDK, and domain owners. Defining interfaces does not establish that an implementation, Schema validator, build chain, or platform evidence already exists. Cross-document status and open items are maintained in the [detailed design index](README.md); execution results follow the [acceptance specification](../acceptance-spec.md).

## 1. Responsibilities and invocation boundaries (P01)

| Component | Responsibilities | Decisions it does not own |
| --- | --- | --- |
| `plugin/manifest` | Strict decoding, content inventory, and compatibility checks; returns an immutable validated description | Cannot grant permissions, select a binding, or execute migrations |
| `plugin/manager` | Durable publication, release registration, candidate preparation, management-operation recovery, references, and retention | Does not bypass the control coordinator to change activation selections |
| `plugin/wasm` | Module compilation, restricted instances, stdin/stdout, imports, budgets, and reclamation | Provides no arbitrary SQL, write, or external-side-effect imports |
| `sdk/wasm` | ABI type wrappers, encoding, error access, build guidance, and compatibility examples | Does not hide invocation failures or turn guest fields into authorization evidence |
| Domain owner | Extension-point input/output, public queries, plan validation, transactional commit, and data migrations | Cannot expose private database handles to the guest |
| Host invocation coordinator | InvocationContext, actual provider and dependency set, commit gate, and authorization revalidation | Does not trust guest-reported versions, identities, or consistency classifications |

Installation and activation are separate operations. `ValidateArtifact` performs static validation only; successful `PublishArtifact` means immutable content has been durably stored; successful `PrepareRelease` means the candidate has completed compilation and migration checks; `Activate` still requires control CAS, the gate, and runtime-graph publication. Release identities, operation states, and errors returned by these interfaces use the public types from the [kernel detailed design](core.md). Implementations may split internal functions without changing these completion conditions.

## 2. Manifest and compatibility decisions (P02)

### 2.1 Common fields

`plugin.json` is a UTF-8 JSON object. Duplicate keys, invalid UTF-8, non-finite numbers, and fields not declared by this version are rejected. An absent field and `null` are different: required fields cannot be `null` unless explicitly allowed; omitting an optional field means it is not declared. Identifiers use `[a-z][a-z0-9]*(?:[.-][a-z0-9]+)*` and are at most 128 ASCII bytes. Versions are `major.minor.patch` without leading zeroes; the first release does not implicitly match prerelease ranges.

| Field | Type / requirement | Constraint |
| --- | --- | --- |
| `schema` | string, required | Fixed value `fons.plugin/v1` |
| `id` | string, required | Stable plugin identity; does not change between releases |
| `version` | string, required | Used to filter compatible candidates; the same version with different digests still identifies different releases and cannot overwrite existing content |
| `kinds` | Nonempty string array, required | Unique items from `native-go`, `processor-wasm`, and `react`; external artifacts must not include `native-go` |
| `requires` | object, required | Contains `host_api`; includes `processor_abi`, `web_sdk`, and `react` as required by the declared kinds; does not declare a runtime for an absent kind |
| `contributions` | Nonempty object array, required | Contribution IDs are unique; each entry follows the table below |
| `queries` | object array, optional, empty by default | Required named read-only queries: `id` and `version`; this is not a grant and cannot contain DSNs or SQL |
| `data_requirements` | object array, optional, empty by default | Each entry has `binding`, a nonempty `capabilities` array, and a `required` boolean; the Application explicitly binds these requirements and the driver verifies them |
| `config_schema` | string, optional | Path to a JSON Schema file within the artifact; if absent, configuration must be an empty object |
| `migrations` | object array, optional, empty by default | Each entry has `owner`, `driver`, `id`, `path`, `checksum`, and `transactional`; see §6 |

Ranges for `host_api`, `web_sdk`, and `react` share the object form `{"min":"1.0.0","max_exclusive":"2.0.0"}`. Compare the three SemVer numeric components and require `min < max_exclusive`. Fuzzy wildcards, `latest`, and installer-selected package versions are unsupported. `processor_abi` is the exact value `processor/v1`. Host/SDK versions only filter candidate compatibility; runtime compatibility examples must still pass. Loading a React plugin also requires the exact shared-runtime tuple defined by the Web detailed design. Falling within a range does not permit loading into an arbitrary React instance. The [Web detailed design](web.md) defines UI contribution fields, shared subpaths, and API version constraints; common fields must not receive a second definition.

| `contributions[]` field | Requirement | Semantics |
| --- | --- | --- |
| `id`, `kind` | Required | Stable ID within the plugin; kind is a member of `kinds` |
| `contract` | Required object | `id` is the extension-point ID and `version` is the exact contract version; the Host must provide that extension point |
| `entry` | Required string | A normalized artifact-relative path for Wasm/React; a factory ID registered in the current binary for native-go |
| `input_schema`, `output_schema` | Required for Wasm | Artifact-relative Schema paths; must match the extension-point contract and cannot relax owner restrictions |
| `plan_contract` | Optional string | Owner plan contract permitted in output; no plan may be returned when this field is absent |
| `ui` | Required object for React | UI contribution description defined by the Web detailed design; forbidden for other kinds |

Design attachments include the [manifest Schema](../contracts/plugin-manifest.schema.json) and a [valid manifest example](../contracts/examples/plugin-manifest.valid.json). The root Schema validates external artifacts and rejects `native-go`; `$defs/manifest` separately describes the registration format of trusted binaries. Uploaders cannot choose that alternate validation entry point. React `ui` references the [Web contribution Schema](../contracts/web-contribution.schema.json). A Schema `$id` is an offline identifier: the Host registers approved Schemas with its local resolver and does not resolve them over the network.

JSON Schema uses Draft 2020-12. Framework envelope Schemas use explicit discriminators such as `oneOf` and `if/then/else`. Plugin-supplied business, configuration, and props Schemas permit only the subset for objects, arrays, primitive types, enums, bounds, and artifact-local `$ref`; remote references, runtime downloads, and executable custom keywords are forbidden. Envelope Schemas do not replace the business Schema inside a field.

Structural and semantic validation are separate. Schema validation checks required fields, types, nulls, unknown fields, kind discrimination, and formats. A strict JSON parser rejects duplicate keys, invalid UTF-8, non-finite numbers, and additional documents. The semantic layer checks range ordering, unique contribution/migration IDs, agreement between declarations and actual files, portable paths, referenced contracts, byte/depth budgets, authorization, and runtime compatibility. Identifier byte limits still require semantic checks because JSON Schema `maxLength` counts characters. These attachments are design deliverables; a production Schema validator has not been implemented.

### 2.2 Installation and activation rejection conditions

Static installation rejects artifacts that fail format, size, path, digest, or source-trust requirements. A valid artifact may be stored as an inactive release. Activation must recheck the current Host API, ABI, Web shared runtime, extension points, data capabilities, configuration Schema, migrations, and grants. A version requiring additional capabilities remains blocked until deployment administrators grant them separately; installation does not expand grants.

Built-in Go descriptions use the same identity and compatibility semantics but originate from the binary's registration inventory. An external manifest claiming `native-go` or a factory ID cannot add or replace Go implementations compiled into the binary. Combined Wasm/React artifacts report backend and frontend states separately. UI files may remain when Web is disabled, but no Web runtime services are created.

### 2.3 Plugin persistent model

The plugin control owner creates this table group, with migrations only when the corresponding capability is enabled. Common types, time representation, migration ledger, and control-operation tables follow the kernel detailed design. SQLite uses TEXT/INTEGER and PG uses TEXT/BIGINT; JSON columns are validated against the same contracts before storage. All fields are non-null unless marked NULL. Revisions are positive 64-bit integers and never wrap. All changes pass through the Host management coordinator, gate, epoch, and CAS; plugins cannot write these tables directly.

| Table | Physical fields | Keys, constraints, and purpose |
| --- | --- | --- |
| `plugin_releases` | `app_id TEXT, plugin_id TEXT, release TEXT, version TEXT, manifest_json TEXT, integrity_json TEXT, artifact_ref TEXT, source_policy_ref TEXT, published_at INTEGER` | PK(app_id,plugin_id,release); index(app_id,plugin_id,version). Version is not unique. Manifest/integrity store UTF-8 text corresponding to the original validated bytes; release is computed from original integrity bytes. The Host generates artifact_ref; arbitrary client-supplied absolute paths are rejected. Content fields are immutable after insertion. Missing or corrupt content is reported through observed state/operation records, not replaced under the same release. |
| `plugin_activations` | `app_id TEXT, plugin_id TEXT, desired TEXT, selected_release TEXT, revision INTEGER, updated_at INTEGER` | PK(app_id,plugin_id); FK(app_id,plugin_id,selected_release)→plugin_releases; desired∈{enabled,disabled}. Disabling retains the selected release; updates use expected_revision CAS. This row describes desired selection only and does not assert successful execution. |
| `plugin_configs` | `app_id TEXT, plugin_id TEXT, contract_version TEXT, config_json TEXT, revision INTEGER, updated_at INTEGER` | PK(app_id,plugin_id); config is validated against the selected release's configuration contract; secrets are stored only as references. Configuration changes during upgrade require explicit migration and a revision increment; missing fields must not silently select new defaults. |
| `plugin_observations` | `app_id TEXT, plugin_id TEXT, host_epoch TEXT, generation TEXT, release TEXT, state TEXT, applied_selection_revision INTEGER NULL, applied_config_revision INTEGER NULL, applied_grant_revision INTEGER NULL, contribution_states_json TEXT, error_code TEXT NULL, updated_at INTEGER` | PK(app_id,plugin_id); FK(app_id,plugin_id,release)→plugin_releases; state uses the kernel observed-state enum; updates match the current epoch/generation. contribution_states records backend/contribution-service states known to the Host for each contribution ID, not that every browser has loaded it. New activation creates a new generation; restart does not reuse historical ready state. |
| `capability_grants` | `app_id TEXT, plugin_id TEXT, revision INTEGER, grants_json TEXT, updated_at INTEGER` | PK(app_id,plugin_id); grants are an unordered set of approved entries, each with fixed `query_id, contract_version, scope_policy_id, scope_params`. Identity/version fields are TEXT and params is a controlled object. The owner resolves resource scope using its policy; current processor/v1 permits read-only queries only. An empty array grants no capabilities. Revocation stores an empty set and increments revision rather than deleting and resetting its version. |

The first approval record for a plugin has empty grants and revision=1; an absent record likewise grants no capabilities. Applied revisions are NULL before the candidate has applied the corresponding selection/configuration/grant. Entering ready requires explicit validated revisions; NULL cannot mean “skip the check.”

A grant is not a copy of the manifest. Manifest `queries` only lists requested capabilities; actual query access remains the intersection of business policy, current grant, owner contract, and resource scope. A missing policy or an unverifiable policy version rejects invocation rather than removing scope restrictions. A future execution ABI must add explicit grant types and migration; a string containing `write` does not authorize side effects.

Releases, activation, configuration, and approvals have separate version dimensions. Changing activation, grant, or configuration saves the corresponding CAS and `runtime_operations` step progress in one control transaction. Relevant admission remains closed until the new runtime view is installed. The plugin envelope does not store browser mount state; Web uses this release/selection group instead of creating a second installation truth.

Disabling, revocation, and artifact deletion are separate operations. A release row or its files cannot be deleted while referenced by activation, pending operations, the current generation, compatibility retention, or backup retention. Reinstalling after complete removal does not automatically revive revoked grants. Cleaning grant history requires a migration protocol that prevents reuse of old authorization versions; the first release retains revocation rows.

## 3. processor/v1 envelopes (P03)

### 3.1 Encoding and entry point

The first release accepts only wasm32 WASI Preview 1 command modules exporting a parameterless, void `_start` and linear memory accessible to imports. It does not accept the component model, memory64, shared memory, background threads, or long-lived instances. The dependency lock fixes supported Wasm instruction features of the compiler/runtime; unvalidated features are rejected during instantiation.

stdin contains one bounded UTF-8 JSON document, followed by EOF after the Host finishes writing. stdout contains one bounded UTF-8 JSON response, with no other bytes or second document except leading/trailing JSON whitespace. Errors and logs must not go to stdout. stderr carries bounded diagnostics that the Host redacts before recording; log content establishes neither protocol results nor success.

Revisions, generations, operation IDs, and other common structures use strings according to the public contract and are not converted to JS floating-point numbers. Business 64-bit integers are decimal strings. Binary content uses only the standard base64 string specified by its Schema and is also bounded by decoded byte length. Business Schemas explicitly declare time as RFC 3339 UTC; arbitrary strings are not automatically interpreted as time. String encoding cannot bypass overall input/output or recursion-depth limits.

### 3.2 Request

The machine-readable envelope is in the [processor/v1 Schema](../contracts/processor-v1.schema.json). stdin must be validated using `$defs/request`, and stdout using `$defs/response`; the root union allowing both must not relax this directionality. Named query requests/responses use `$defs/queryRequest` and `$defs/queryResponse`, respectively. The [request example](../contracts/examples/processor-request.valid.json) and [successful response example](../contracts/examples/processor-response.valid.json) use synthetic identities and digests solely for structural validation; they are not evidence of installed artifacts.

```json
{
  "abi": "processor/v1",
  "invocation_id": "opaque-host-generated-id",
  "provider": {
    "id": "example.normalizer",
    "release": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    "generation": "opaque-generation"
  },
  "contract": {"id": "example.normalize", "version": "1.0.0"},
  "binding_revision": "7",
  "config_revision": "3",
  "input": {"text": " hello "},
  "snapshot": {"document_revision": "12"},
  "config": {}
}
```

All fields above are required. Extension-point Schemas constrain the value types of `input` and `snapshot`. When no snapshot is available, use `null`; the corresponding Schema must allow it. `config` is a validated, redacted object and excludes resolved secret values. A business `operation_id` appears in input only when explicitly required by the extension point; it does not grant access to another caller's receipt.

`provider` and version fields correlate calls and prevent package mismatches. Actual authorization, deadline, resource scope, business policy, grant, and dependencies remain with the Host. A guest changing these values cannot change its instance identity; the returned `invocation_id` must equal the current value. The Host may expose remaining deadline to the SDK, but the guest cannot extend the Host's actual deadline.

### 3.3 Response

A successful response contains only `abi`, `invocation_id`, `ok: true`, required `result`, and optional `plan`. `result` conforms to the output Schema; absence of a result requires that Schema to explicitly allow `null`. `plan` is `{"contract":"example.plan/v1","value":{...}}` and must use an owner contract registered by the extension point. No arbitrary SQL, table names, connection IDs, or generic “modify every field” plan is provided.

A failed response contains only `abi`, `invocation_id`, `ok: false`, and `error`. `error` has the structure `{"code":"owner-defined-code","message":"safe text","details":{}}`; `details` is optional and the other fields are required. Business error codes must be declared by the extension point; unknown codes are mapped to protocol errors. A guest cannot declare itself retryable, committed, or authorized; the Host determines retry and commit state.

The Host accepts a response only after normal exit/`proc_exit(0)`, a complete valid response, no exceeded budget, and no cancellation. Nonzero exit, trap, timeout, cancellation, missing response, duplicate keys, unknown fields, incorrect invocation ID, exceeded limits, or an invalid plan produce no business commit. Even success already written to stdout is rejected if followed by a trap or cancellation.

## 4. Read-only host imports (P04)

To avoid observing different versions when first asking for a length and then executing the same query, query execution and result copying use one read with an immutable result handle. The `fons_query_v1` module exports four functions.

```text
query_open(req_ptr: i32, req_len: i32) -> i32
query_len(handle: i32) -> i32
query_read(handle: i32, dst_ptr: i32, dst_capacity: i32) -> i32
query_close(handle: i32) -> i32
```

The [independent Go 1.26.0 guest](../../examples/processors/compat/main.go) calls all four imports. The [machine profile](../contracts/processor-v1.abi.json) pins their exact signatures and the WASI allowlist. Incompatible changes require a new ABI identifier. Applications remain responsible for registering and enforcing owner schemas.

| Call | Success behavior | Failure behavior |
| --- | --- | --- |
| `query_open` | Copies and strictly parses the request, executes one controlled query, stores a bounded complete JSON response, and returns a positive integer handle | Returns a negative transport error and creates no readable handle |
| `query_len` | Returns the exact response byte length, strictly less than `2^31` | Returns a negative value for an invalid/closed handle |
| `query_read` | If capacity suffices, copies the entire response once and returns the copied length; the same immutable response can be read repeatedly | Returns `-2` without writing any bytes if capacity is insufficient; returns another negative value for invalid memory or handle |
| `query_close` | Releases the response buffer and returns `0` | Returns `-3` for an unknown or closed handle; does not remove dependencies already recorded by the Host |

Negative transport errors are fixed: `-1` invalid memory/encoding/request structure; `-2` insufficient destination buffer; `-3` invalid handle; `-4` exhausted query/response/handle budget; `-5` cancelled invocation or elapsed deadline; `-6` the Host cannot complete a safe query. They cannot be interpreted as business “not found.” Business rejection, missing data, and dependency conflicts use normal JSON error responses; diagnostics must not reveal the existence of unauthorized objects.

A request is `{"query":"example.document.get","version":"1.0.0","input":{...}}`, with all three fields required and no additional fields. Source IDs, caller identity, grants, SQL, and consistency-downgrade switches are forbidden. A result is `{"ok":true,"value":...}` or `{"ok":false,"error":{"code":"...","message":"..."}}`, with mutually exclusive field sets. The query owner declares public error codes. Version information may appear inside value if business logic needs it, but the Host records dependencies independently.

Every import must perform these checks:

1. Interpret pointers and lengths as unsigned wasm32 values, use a wider integer to validate addition and bounds, and reject overflow or access beyond current memory. Do not retain guest memory slices across calls or memory growth.
2. Verify that the handle belongs to the current instance. Allocate positive integer handles monotonically without reuse; handles are invalid across instances. Bound total queries per invocation, simultaneously open handles, and total response bytes separately. Every `query_open` attempt consumes a query count, including malformed, rejected, and subsequently closed results, so failed retries cannot bypass budgets. Release all remaining handles when the instance ends.
3. Obtain identity, actual provider/grant, resources, and remaining budget from the Host-retained InvocationContext, then have the target owner recheck access. Being listed in a manifest is not authorization.
4. Require an owner-registered read-only operation; query interfaces must not cause business writes or external side effects. Internal Host diagnostic counters do not change business facts.
5. Record source identity/generation, actual record or collection versions read, and the owner-declared consistency use in the invocation dependency set. The guest cannot delete, relabel, or overwrite dependencies. Failed queries return no unauthorized data.
6. Inherit the invocation deadline and process cancellation while waiting for the database, buffering, and before returning. Guest-instruction termination alone is insufficient. Revocation prevents new query admission; plaintext already returned cannot be recalled.

By default there are no preopened filesystem directories, environment secrets, or network sockets. WASI provides only restricted stdin/stdout/stderr, clocks, randomness, and basic runtime capabilities needed by Go command execution; all file descriptors remain subject to Host configuration and budgets. The exact WASI import allowlist must be validated and locked with the actual toolchain, not automatically expanded from module declarations. A processor using time/randomness is not a deterministic function; its extension point declares recomputation semantics.

## 5. Processing chains, dependencies, and short commits (P05)

An extension point explicitly declares `single`, `pipeline`, `aggregate`, or `observe`; the initial write chain only requires `single` or `pipeline`. A binding stores an ordered provider set, not selection by manifest priority. Each provider's input/output Schema must match its adjacent stages; the Host validates after every stage. Failure of any required write-chain stage terminates the chain. An undeclared fallback must not run.

F2a upgrades F1 `extension_bindings` to the parent table `(app_id, extension_id, contract_version, mode, revision, updated_at)` and adds `extension_binding_members(app_id TEXT, extension_id TEXT, position INTEGER, provider_id TEXT)`. Member PK is (app_id,extension_id,position), with an FK to the parent; positions are nonnegative and contiguous from 0, and provider_id is unique within a binding. Single requires exactly one member and pipeline at least one. Member-list changes and parent revision+1 commit in one control transaction. Migration converts F1 provider_id to position=0, then removes that column from the parent. An older binary rejects the new structure via framework_schema instead of continuing to use the old column. The first release does not enable aggregate/observe write combinations; unimplemented modes are explicitly rejected.

Invocation start fixes binding/config revisions, provider release/generation, grants, and InvocationContext. The Host/owner creates the initial snapshot, with subsequent imports adding actual dependencies. The entire chain stays outside a business write transaction. Later stages cannot narrow earlier dependencies or treat a failed stage's partial plan as a committable result.

The Host validates the final plan's owner, object scope, command parameters, output size, and dependency completeness, then follows AR04/AR06: acquire shared commit gate → revalidate current identity/grant/runtime versions → begin target-source short transaction → lock and check epoch/fencing → protect dependencies and predicates → apply the owner plan, receipt, and required audit/outbox in the same transaction → confirm commit. Reading a version once does not give a query cross-source atomicity. Cross-source read-only values may serve only explicitly permitted stale reference uses; other cross-source constraints are rejected under AR07.

A version conflict invalidates the entire old plan. An extension point may declare bounded recomputation, but it must create a fresh invocation snapshot and instance and reauthorize; it cannot relabel an old plan with new versions. Cancellation or timeout before commit prevents commit. Once a transaction's commit result is unknown, recover using the original operation ID and actual-source receipt; the ability to recompute a guest does not authorize duplicate writes to another source. Pure-result queries still apply current access rules before output.

## 6. Immutable artifacts and installation recovery (P06)

### 6.1 Content identity and paths

The unpacked layout follows the overall design: `plugin.json`, `integrity.json`, `processor.wasm`, `public/`, `contracts/`, and optional `migrations/`. `integrity.json` contains `schema: "fons.integrity/v1"` and a `files` object. Keys are normalized relative paths; values are `{"size":"decimal-byte-count","sha256":"64-lowercase-hex-digits"}`. It lists every regular file except itself, must include plugin.json, and permits no unlisted files.

Release is `sha256:` followed by the SHA-256 of the **original UTF-8 bytes of integrity.json**. The installer must not parse and reserialize before hashing; semantically equivalent inventories with different bytes identify different releases. The inventory digest then constrains each file's actual length and digest, avoiding a circular hash caused by an embedded release inside the manifest. An archive digest may be recorded additionally but does not replace this release identity.

Paths must be relative and `/`-separated. Reject empty segments, `.`, `..`, absolute paths, drive letters, backslashes, NUL, Windows reserved names, trailing dots/spaces, and collisions after case folding. Extraction rejects symlinks, hard links, device files, and undeclared entries; separately bound entry count, individual file size, total extracted size, and path length. Windows and Linux use the same strictest portable rules. Since source-path files can change during validation, copy them into private staging and verify actual bytes; a one-time path check followed by opening an arbitrarily replaced file is insufficient.

Digests establish integrity, not provenance. The first release installs only local artifacts authorized through deployment management; it does not automatically download, build, or execute package scripts. Until public distribution signing, trust-root, and revocation protocols are frozen, it makes no promise of a public marketplace or automatic activation of remote untrusted artifacts.

### 6.2 Durable steps and crash decisions

| Step | Durable facts and recovery rules |
| --- | --- |
| S1 Validate private staging | Validate files and source; there is no release DB reference; unused staging may be cleaned after a crash |
| S2 Durable publication | Finish writing and flushing in the target filesystem, atomically publish the immutable digest directory, and complete required directory durability. For cross-volume input, first copy into staging on the target volume; never expose content while copying |
| S3 Register release and staged operation | In a control transaction store release/manifest digest/location and operation ID; identical request replay returns the same operation; the DB references only content whose durable publication is confirmed |
| S4 Prepare candidate | Check migrations, compilation, and dependencies. Record candidate failure reasons while the usable old instance preserves its semantics; enter maintenance before a destructive migration |
| S5 Gate and control CAS | Close relevant new admission, drain short commits under the exclusive gate, check expected revision, and save activation selection. Unknown results remain blocked until actual control facts are reconciled |
| S6 Publish runtime graph | Install runtime state for the new selection and open allowed admission after the new instance is ready; the old generation cannot acquire new write admission |
| S7 Drain and finish | Mark succeeded only after old background resources exit and operation steps are fully reconciled; stop timeout means needs-restart/failure, not successful safe unloading |

A crash after S2 and before S3 leaves orphan content eligible for cleanup under retention policy. After S3, matching filenames do not prove valid content: restart must verify the registered release. A crash after S5 and before S6 recovers from persisted control state without restoring old grants/bindings on its own. An unconfirmed commit or missing artifact blocks the corresponding capability. Upgrade failure does not automatically roll back an already effective schema.

The artifact adapter's durable-publish operation requires native Linux/Windows evidence, especially Windows file occupancy, directory durability, and interruption windows. An implementation unable to prove durable completion of S2 cannot report S3 success; it may explicitly report unsupported safe publication and prevent activation. Successful ordinary rename alone does not prove power-loss durability.

### 6.3 Migrations and reference retention

Only the trusted owner installation path executes migrations, validating driver, owner, migration ID, checksum, dependencies, and declared transaction mode. S4 migrations also obey the owner's gate, ownership, and migration-lock protocol; calling them “candidate preparation” does not bypass write barriers. Wasm has no DDL import. Approval to install code is not approval for migrations owned by arbitrary domains. A changed checksum for an applied migration stops execution. Coexisting old/new instances require mutually compatible schemas; otherwise close relevant reads/writes and drain before migrating. The migration ledger determines failure recovery; nontransactional DDL must not be blindly repeated.

Before cleanup, inspect persisted activation selections, pending operations, backup retention requirements, and running-generation references. Do not reclaim backend files before their instances drain. UI retention follows the bounded compatibility window in the Web design, requiring refresh after expiry rather than waiting for every browser to release resources. GC and activation selection serialize reference changes through the same management coordinator. Mark reclaimable candidates and recheck references before deletion so a concurrently selected release is not removed. Failed deletion retains retryable state. Disabling preserves domain data; purge is a separate management operation.

## 7. Budgets, errors, and observation (P07)

Effective budgets are the intersection of deployment configuration, extension-point limits, and runtime capabilities. Plugins cannot raise their own limits. Every limit is an explicit finite positive value. Missing required budgets reject the relevant execution capability. A limit of `0` cannot enable unlimited use. The [F2a budget](../../tests/f2a/budgets.json) specifies the measured amd64 profile. The table also includes targets for later configurations.

| Budget field | Unit and limit behavior |
| --- | --- |
| `artifact_bytes`, `artifact_files`, `compiled_cache_bytes` | Bytes/entries; reject oversized installation; cache may evict unreferenced items, while busy objects cannot expand past limits |
| `memory_pages` | 64 KiB pages; constrain maximum module memory and growth, not just initial memory |
| `input_bytes`, `output_bytes`, `stderr_bytes`, `json_depth` | Bytes/levels; streaming counts and bounded parsing; exceeding a limit terminates the invocation |
| `query_count`, `open_query_handles`, `query_response_bytes` | Count/handles/cumulative response bytes; include per-invocation budget already consumed by closed handles |
| `concurrency`, `queue_length` | Instances/queued requests; overload when full; waiting also consumes deadline |
| `execution_timeout_ms`, `cancel_grace_ms` | Milliseconds; deadline covers queueing, instantiation, guest execution, and imports; cancellation timeout blocks the runtime capability and reports required recovery |
| `chain_length`, `recompute_attempts` | Counts; bound chain length and recomputation after conflicts without unlimited retry |

Compiled-cache keys include at least release, actual Wasm file digest, runtime version, compilation options, and ABI configuration. Cache values reuse compiled modules only, not execution instances carrying memory, handles, or permissions. Every instance exit releases query handles, WASI descriptors, memory, and scoped resources. The Host also bounds the global runtime budget rather than controlling per-plugin peaks alone.

External errors follow the common error envelope, with namespaced causes in a safe `reason`. The following mappings apply; guest-reported code cannot directly override the public code or retry instruction:

| Cause | Public code | Default retry |
| --- | --- | --- |
| `plugin.manifest-invalid`, `plugin.integrity-failed`, `plugin.protocol-invalid` | `INVALID_ARGUMENT` | `never`; repair the artifact/implementation |
| `plugin.incompatible` | `UNSUPPORTED_VERSION` | `after-change` |
| `plugin.trap` | `INTERNAL` | `never`; a trap does not authorize automatic repetition of an unknown operation |
| `plugin.resource-limit` | `RESOURCE_EXHAUSTED` | `after-change`; an interface may declare bounded `same-operation` retry for transient queue overload |
| `plugin.query-denied` | `FORBIDDEN` | `never` |
| `plugin.artifact-missing` | `DEPENDENCY_BLOCKED` | `after-change` |
| `plugin.timeout`, `plugin.cancelled` | `DEADLINE_EXCEEDED` or a common cancellation reason | Follow command policy only when non-commit is known |

The Host's commit state determines whether recomputation is allowed, recovery is needed, and durable facts exist. A plugin error cannot turn `pending-reconcile` into safe retry. Any invocation that has entered target commit with an unknown result must instead use `COMMIT_UNKNOWN` / `reconcile`, retain the original operation ID, and not be masked by these local errors.

Logs correlate at least request/invocation/operation IDs, plugin ID, release, generation, contract, binding revision, execution stage, and limit type. They do not record complete input, secrets, or arbitrary raw guest logs. Measure cold compilation, fresh instantiation, guest execution, imports, encoding, queueing, short commits, and cleanup separately so aggregate throughput does not conceal instantiation cost.

## 8. Acceptance mapping and open items (P08)

| Provision | Required cases | Overall acceptance mapping |
| --- | --- | --- |
| P02/P06 | Incorrect kind, incompatible range, additional grant requirements, tampered content, path escape/case collision, unlisted files, crash between publication and DB registration | A07 |
| P03 | Actual Go guest round trip; large-integer/base64 boundaries; duplicate keys, double response, wrong invocation, trap after successful output | A06 |
| P04 | Insufficient buffer without requery, out-of-bounds memory, cross-instance handles, use after close, query cancellation, unauthorized object access, dependencies that cannot be removed | A04/A06 |
| P05 | Mid-chain failure without commit, binding/grant/generation changes, collection-predicate changes, rejection of cross-source strong constraints, unknown-commit receipt reconciliation | A03/A04/A05 |
| P06 | Activation failure after migration, unknown control-CAS result, resource-drain timeout, missing artifact, concurrent GC/activation, old-UI retention expiry | A02/A07/A11 |
| P07 | Limits exactly met/exceeded by one unit, saturated concurrent queues, timed-out imports exiting, resource growth after prolonged repeated invocations | A06/A12 |

[Native acceptance](../f2a-acceptance.md) records the tested ABI and remaining release conditions.

1. Go 1.26.0 and wazero v1.12.0 passed the independent guest, directional schema, memory, cancellation and malformed-protocol checks on Linux amd64 and Windows Server 2022 amd64. The public guest SDK and the wider platform matrix remain open.
2. The native runs exercise the unchanged F1 budget with built-in, single and three-stage processing. Longer chains, sustained resource growth and release-level service targets require separate evidence.
3. **Durable-publication adapters:** durable publication and file-occupancy strategies need actual execution and fault evidence on all four targets; otherwise installation support for the affected target remains blocked.
4. **Public distribution:** signatures, trust-root updates, revocation, and rollback-attack protection require a separate design. Controlled local installation in the first release must not be described as public-marketplace support.
5. **Public-contract freeze:** until exact Schemas, actual SDK compilation, compatibility examples, and the preceding blockers are closed, this document permits versioned revisions. Missing runtime evidence does not relax established mandatory boundaries for authorization, ownership, gate, same-source transactions, or absence of side effects.
