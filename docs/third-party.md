# Third-party components by build

English | [简体中文](third-party.zh-CN.md)

The [inventory](third-party.json) records the dependency side of [O02](detailed-design/README.md). Maintainers still choose how Fons and its SDKs may be distributed. This review grants no rights to Fons, the external services or their binaries.

## Reproduce the check

Use Linux amd64, Go 1.26.0, Node 24, Python 3.11 or newer and a trusted checkout. Prepare a clean module cache with the locked dependencies. Build all three projects using the [workspace procedure](f2-workspace.md). A successful [F2 run](f2-acceptance.md) with the same Go toolchain also prepares the Web inputs. Only the preparation steps may need network access.

```bash
go mod download
for project in web examples/web/editor examples/web/inspector; do
  (cd "$project" && npm ci --ignore-scripts --no-audit --no-fund && npm run build) || exit 1
done
python3 -B scripts/verify_licenses_test.py
npm run verify:licenses -- --notices "$(mktemp -d)/notices"
```

The [checker](../scripts/verify-licenses.py) disables Go module downloads. It compares the exact lock hashes, Go package lists, Go module checksums, bundled modules, installed npm metadata, local SDK copies, Web release bytes and original notice hashes with the reviewed inventory. It will not rewrite the baseline. If inputs change, review the actual upstream terms, dependent profiles and affected notices before updating the inventory in a paired decision. A clean install also verifies the npm archive integrity declared by each lock.

Omit `--notices` for verification alone. The optional export requires a new directory outside the checkout. Read the `components` list for a profile in `index.json`. Each component maps upstream filenames to SHA-256 values in `files`. Keep the matching `<digest>.txt` bytes with their original attribution and any applicable patent terms. The export contains 41 distinct files across all profiles, including tooling. The machine inventory itself contains only hashes and metadata.

## Scope and interpretation

The 16 Go profiles include six [command builds](f2-workspace.md) for each amd64 target, three optional Windows service builds, and the independent WASI guest. The six include the [offline tool](f3-recovery.md). We check 21 external Go modules, Go itself, four toolchain-vendored modules and the embedded IANA 2025c data. The default build still selects 151 packages on Linux and 168 on Windows. A Windows dependency list generated on Linux is static evidence only. Package selection occurs before linker dead-code elimination.

Component `license` identifies the primary upstream license. Read the additional notices too. For example, modernc.org/sqlite translates the public-domain SQLite 3.54.1 amalgamation and modernc.org/libc carries musl and other notices. Their upstream lists include test-only or unused code. No selected profile imports sqlite-vec or the optional SQLite vfs package. The Wasm build keeps the wazero notice. The time zone entry preserves the toolchain's public-domain attribution.

The [Web lock](web-v1.md) selects react and react-dom 19.3.1 and scheduler 0.28.0 for the shared runtime. Neither plugin bundles a private copy. Seven more packages are build or test inputs. The 26 optional esbuild platform entries carry lock metadata only. Their binaries, the browser, PostgreSQL 17.12, Redis 8.0.2 and the operating system are separately supplied. Shipping any of these, another build, a modified upstream component or a container requires its own review.
