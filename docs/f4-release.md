# Private amd64 release rehearsal

English | [简体中文](f4-release.zh-CN.md)

The [reviewed pair](evidence/f4/amd64-preview-20261229/index.json) contains the default CLI, the independent headless notebook, a private Go module proxy, a locked starter project, two guides, the compiled API inventory and original dependency notices in each ZIP. The optional Web executable is rebuilt for comparison. Neither ZIP includes a Web service, database, credentials, installer or private key. No binaries are published on GitHub.

For the later module checks, minimum systems and sign-off conditions see the [freeze review](f4-freeze.md), [support matrix](f4-support.md) and [production procedure](f4-production.md). These original archives remain unchanged.

## Verified inputs

Product source [`fea5bee`](https://github.com/molicherry/Fons/commit/fea5beefe74e776785cc2a55e5d4ebfd50d0ceec) remains the exact [F3 candidate](f3-preview.md). The packaging and [SDK review](f4-compatibility.md) ran at [`49f4d43`](https://github.com/molicherry/Fons/commit/49f4d43909c19fba5185bea4f8a20e606e75291c). The release reviewer arrived in [`98d6432`](https://github.com/molicherry/Fons/commit/98d6432968967c581a75fecbf79269f94dab745e). This separation keeps the program, data transitions and SDK export unchanged as the evidence is recorded.

| Archive | Bytes | SHA-256 |
| --- | ---: | --- |
| `fons-fea5bee-linux-amd64.zip` | 18,171,829 | `c2ad311c5fc1c03e21d41c9a660fb90ca14e2a3e81decd0286a544d98167d58e` |
| `fons-fea5bee-windows-amd64.zip` | 17,825,859 | `4dfd66133fca3755252f676cd8b6ba674974efc2cd387420508e9ca2c226e33d` |

[Windows run 52425149411](https://github.com/molicherry/Fons/actions/runs/52425149411) ran on Server 2022 build 20348. The [native report](evidence/f4/amd64-preview-20261229/windows.json) agrees with the [Linux reproduction](evidence/f4/amd64-preview-20261229/windows-cross.json) on archive length, hash, manifest, nine application and SDK pairs and the distinct earlier Windows program. The workflow uploaded only `report.json` and `sdk.json`. The GitHub artifact checksum covers those two reports inside an Actions ZIP. It differs from the private package checksum.

The [Linux report](evidence/f4/amd64-preview-20261229/linux.json) also reproduced byte for byte. Both platforms retained the default CLI digest, size and dependency graph from F3. The two independent caches reproduced the headless and Web profiles. Windows ran the four application tests under each profile and ran the PowerShell instructions. See [the build procedure](f4-preview.md) to repeat native qualification.

## Verify, recover and stage

Use a trusted clean checkout with full history on Linux amd64, Python 3.12 and an independently trusted digest of the F4 index. This trial used `397d8c13b0faa5acf5479331c29442b1663ccc4f0b8e6b01ad91bcddfa7dfb8c`. Verify that value out of band. A checksum received alongside untrusted bytes cannot authenticate them. Set `index_pin` in the shell below. Reports-only review requires no Go, npm or running database.

```bash
set -eu
umask 077
trial=$(mktemp -d)
python3 -B scripts/review-f4.py --index-sha256 "$index_pin"
```

The [reviewer](../scripts/review-f4.py) checks the five report hashes, measured F3 inputs, native Windows run and attempt, separate cross-build, both SDK probes, earlier handoff, upgrades and rollback. If the original Actions ZIP is still available, add `--artifact <path>` to match the service checksum and both raw reports. Only initial collection verifies live workflow status. The offline index preserves the observed IDs and digests after artifact expiry.

**If the private ZIPs are already available**, set `linux_zip` and `windows_zip` to the two trusted paths. Omit `--stage` to verify only.

```bash
python3 -B scripts/review-f4.py --index-sha256 "$index_pin" \
  --linux "$linux_zip" --windows "$windows_zip" --stage "$trial/release"
```

**To recover both ZIPs from source**, use a fresh destination. Prepare Go 1.26.0, Node 24, `go mod download` and `npm ci --prefix web --ignore-scripts --no-audit --no-fund`. For a disconnected machine, supply the trusted Go download cache and a writable copy of the npm cache populated for the locked versions, then use `npm ci` with `--offline`. The Web dependencies supply original notices. The rebuild runs offline and requires the original ZIP digests. It supplies no new Windows execution result.

```bash
python3 -B scripts/review-f4.py --index-sha256 "$index_pin" --rebuild --stage "$trial/release"
```

**After either path**, check the sealed directory and extract only the required target. Set `win_pin` to the independently checked Windows package digest. The [portable inspector](../tests/f4/delivery.py) needs only Python's standard library and does not execute any program in the ZIP.

```bash
python3 -B scripts/review-f4.py --index-sha256 "$index_pin" --verify "$trial/release"
(cd "$trial/release" && sha256sum --check SHA256SUMS)
python3 -B tests/f4/delivery.py "$trial/release/fons-fea5bee-windows-amd64.zip" \
  --target windows/amd64 --sha256 "$win_pin" --extract "$trial/windows app"
```

The two ZIPs, `release.json` and `SHA256SUMS` are written and read back before `READY`. The marker contains the SHA-256 of the canonical release manifest, `78fe894abf52415492fef8fd230a2d1452328bde906291f7c943fa2e1acca006`. Verify the complete directory even when the marker exists. On failure keep the previous release, isolate partial output and retry in a new directory. Never add a missing marker manually.

## Check the Windows archive directly

On a Windows recipient machine, obtain the trusted inspector independently. Run from the source checkout in PowerShell. Set `$zip` to the full path of the private Windows ZIP and `$winPin` to its separately authenticated digest. Choose a private parent with a short path. The example refuses to replace an existing installation.

```powershell
$dest = Join-Path $env:TEMP 'fons preview'
python -B .\tests\f4\delivery.py "$zip" --target windows/amd64 --sha256 "$winPin" --extract "$dest"
if ($LASTEXITCODE -ne 0) { throw 'Package rejected' }
Set-Location -LiteralPath $dest
```

## Activation and recovery

Follow the [Windows](f4-windows-guide.md) or [Linux](f4-guide.md) guide. Stop writers, retain the exact old binary and a consistent backup, then rehearse on an isolated copy. The notebook follows 1 → 2 → 3 → 4. The Windows checks interrupted and resumed each selection and verified each retained pair in reverse. A stale executable, wrong pin, same-revision replacement or skipped revision must fail. Verify previous receipts, authorization, new writes and a clean restart before cutover. Reconcile any later accepted writes before returning to an older copy. For a workspace with additional sources or Wasm artifacts, use its own [coordinated restore](f3-recovery.md).

## Origin and release limits

This private rehearsal has no official signature. If a trusted operator supplies a detached OpenSSH signature of the exact `release.json` bytes, an allowed-signers file and a current revocation list, verify them outside the release folder. The identity is `fons-preview` and the namespace is `fons-private-preview-v1`. Supply all three files together. Omitting all three performs digest checks only. The signer policy and revocations must come from a trusted independent channel.

```bash
python3 -B scripts/review-f4.py --index-sha256 "$index_pin" --verify "$trial/release" \
  --signature "$signature" --allowed-signers "$allowed" --revoked "$revoked"
```

Use the [failure rehearsal](../scripts/review_f4_test.py) with both ZIPs and OpenSSH. It generates a temporary test key, tests the actual manifest, rejects altered contents, wrong identity, wrong namespace and a revoked signer, and discards the key. The same exercise covers substitution, interruption before `READY`, missing files, links and overwrite attempts.

```bash
python3 -B scripts/review_f4_test.py --index-sha256 "$index_pin" \
  --linux "$trial/release/fons-fea5bee-linux-amd64.zip" \
  --windows "$trial/release/fons-fea5bee-windows-amd64.zip"
```

`python3 -B scripts/review-f4.py --index-sha256 "$index_pin" --require-public` must exit unsuccessfully. The [distribution license](third-party.md), official names and origins, production signing and revocation, public Go SDK freeze, minimum OS and service matrix, ARM64 and physical recovery remain open. The tool cannot publish, tag, upload or change the active deployment.
