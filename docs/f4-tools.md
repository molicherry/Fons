# F4.1 • Develop an independent application

English | [简体中文](f4-tools.zh-CN.md)

The private developer kit `0.1.0-rc.1` contains `bin/fons`, `bin/fons-install` and `share/`. Use the executable's full path to keep the [runtime CLI](f1-headless.md) separate. Keep all three together. Use Go 1.26.0 on Linux or Windows amd64. Verify the kit against a trusted digest before use. Treat project code, build scripts and local caches as trusted inputs. A build or a test can execute code.

## First run

Use a new directory outside the source checkout. Paths with spaces work. The example uses a POSIX shell.

```sh
F=/absolute/path/to/kit/bin/fons
"$F" doctor
"$F" new --module example.org/inbox inbox
cd inbox
"$F" doctor
"$F" test
"$F" dev --check
"$F" build
"$F" package
```

In PowerShell use `$F = 'C:\kit\bin\fons.exe'` and `& $F new --module example.org/inbox inbox`. Change into `inbox` and use `& $F doctor`, `& $F test`, `& $F dev --check`, `& $F build` and `& $F package`.

`new` uses a fresh directory in the current working directory. Use a lowercase letter followed by up to 47 lowercase letters, digits or hyphens. Avoid a trailing hyphen and reserved Windows names. Module path components use the same alphabet. Choose a domain you control. The example domain is a placeholder. Keep the generated `fons.json` field order, LF line endings and module locks. The project has no dependency on a sibling Fons checkout.

| Template | Command | Entry points |
| --- | --- | --- |
| Minimal | `fons new inbox` | Local owner, SQLite, stdin/stdout. No listener. |
| Headless | `fons new --template headless queue` | Same repository, per-request editor and reader checks. |
| Web | `fons new --template web board` | Headless policy, loopback HTTP, React editor and UI sources. |
| Plugin | `fons new --template plugin tidy` | Independent Go processor, WASI, no Host or database. |

## Work on the application

1. `doctor` checks the toolchain and reviewed assets. Inside a project it checks the project and module locks, resolves imports with a private file proxy and runs `go mod verify`. The first run populates a dedicated user cache. Go may print “downloading” for local reads. Workspace overrides, proxy fallback, automatic toolchain switches and inherited build flags are disabled. See the [exact module review](f4-freeze.md). The kit accepts only its locked Go dependencies.
2. `dev` uses a new disposable database on each application run. `dev --check` opens it with no service credentials, checks startup and closes it without accepting requests. A regular run emits one readiness line and accepts one JSON object per line. End stdin to drain. Never use it for durable records. `test` runs the independent Go tests without cached results.
3. In `records.go` change validation, target selection, queries, planning and the transaction together. Preserve old migration strings. Append a statement for the next revision. Keep the command and query IDs, access, retry window, module versions and dependencies compatible. Bump `revision` in `fons.json` by exactly one for a release. A program change at the same revision cannot replace an existing installation.
4. `build` emits a new directory. `package` rebuilds into a new ZIP, even if a previous build exists. Both use `dist/` by default. Use `--out` with a fresh destination and an existing parent. Only applications support `--target linux` or `--target windows` on amd64. A cross-build needs native verification before delivery.
5. Keep the ZIP digest returned by `package` in a trusted, separate channel. The package includes program bytes, notices, metadata and only the selected presentation or processor files. It has no automatic directory inclusion. Review code and `go:embed` directives to avoid embedding credentials. Do not store tokens in source. See the [installation guide](f4-install.md).

### Command and receipt

Run `fons dev` in the minimal directory. Send the first line, copy its `value` into `operation_id` and send the next lines. A lost acknowledgement must be reconciled with `result` or the same ID and exact input inside the one-hour window. A fresh ID can create a second business action.

```jsonl
{"action":"new","name":"example.transform.put","data":{"record_id":"one","expected_revision":"0","text":"draft"}}
{"action":"invoke","name":"example.transform.put","operation_id":"REPLACE","data":{"record_id":"one","expected_revision":"0","text":"draft"}}
{"action":"query","name":"example.workspace.get","data":{"record_id":"one"}}
{"action":"result","name":"example.transform.put","operation_id":"REPLACE","data":{"record_id":"one"}}
```

A new record starts at `"0"`. A successful write increments the revision. The owner compares that revision atomically. Text is limited to 1,024 UTF-8 bytes. Keep lines below the configured byte limit, initially 65,536. A line carries either a value or a public error code. Treat an unexpected exit as an unknown result until reconciled.

### Headless and Web

Use a private launcher to inject two distinct random 32-byte lowercase hex secrets as `FONS_EDITOR_TOKEN` and `FONS_READER_TOKEN`. Supply the selected secret in the `token` field of each request over a private pipe. The editor can write. A reader can read projections and receipts except for the record `private`. Result checks apply to the stored scope even during replay. The example uses two process identities. Replace them with your own authentication, expiration and revocation policy before sharing a service.

Web prints a loopback `url`. Send `{"action":"session","token":"REPLACE"}` on the private control pipe. Open the URL locally and paste `value.token` into the session form. Keep the pipe open. Never put credentials in a URL or logs. The sample trims outer ASCII spaces and uppercases ASCII letters on save.

For unchanged UI sources, the kit uses the pinned [Web SDK v1](web-v1.md) runtime and editor. To edit the contribution, use Node 24 and run `npm ci --prefix ui --ignore-scripts --no-fund --no-audit` in the project. Use `--offline` with a warmed npm cache. Edit `ui/index.tsx` and `ui/editor.css`. The CLI type-checks and builds the changed editor with local packages. The runtime, SDK, plugin identity, file names and lock remain fixed. No npm or Node process runs in the installed application.

### Processor

Use `fons test` and pipe `{"abi":"processor/v1","invocation_id":"sample","input":{"text":"  hi  "}}` to `fons dev`. `build` emits `plugin/` with the Wasm module, schemas, manifest and integrity index. Pass that directory, its `release` pin and the project ID to the [existing processor Host](f2a-processors.md). Installation, authorization, activation and binding are independent. The application installer rejects processor ZIPs. See the [ABI](processor-v1.md). Never grant permissions merely to make an incompatible plugin start.
