# Production release requirements

English | [简体中文](f4-production.zh-CN.md)

**Disposition on 2026-12-29.** The [Go source review](f4-freeze.md) passed for a bounded preview. The [measured profiles](f4-support.md) support a private rehearsal. Public release is withheld. The original two archives remain unchanged. The separate [F4.2 application installer](f4-apps.md) is available for private review. No tag, production signature, image or public package was created. A public Git repository alone grants no redistribution rights.

For current workspace changes use the [F4.3 procedure](f4-3.md). Run the historical commands below inside its `40d5627` reference clone. The original validators deliberately refuse changes to product inputs.

## Evidence and commands

Start from a trusted clean checkout with full Git history and Python 3.12. Review code was introduced at [`19abb71`](https://github.com/molicherry/Fons/commit/19abb71f326a94add0818b7859b202e560ef1ec6). Independently confirm the [index](evidence/f4/amd64-review-20261229/index.json) SHA-256 before setting `pin`. This review used `ec50cafafd51a27d025527e53d747ea3b8cfaea69753ef6e6c7c393056851750`. Treat a digest next to an untrusted download as unverified. The [CI check](../.github/workflows/f4-qualification.yml) catches unintended drift in this branch. It cannot authorize a release or prove that a reviewer approved a change to the verifier itself.

```bash
set -euo pipefail
umask 077
trial=$(mktemp -d)
python3 -B tests/qualification/review.py --index-sha256 "$pin" --out "$trial/observations.json"
python3 -B -m unittest discover -s tests/qualification -p '*_test.py'
```

The command above verifies stored observations only. For the complete rehearsal, set `pair` to the [five original private files](f4-release.md) and install OpenSSH `ssh-keygen` with the `-Y` interface. Use a new output path outside the reviewed inputs. To compare the two unmodified Actions artifacts from [run 52442317256](https://github.com/molicherry/Fons/actions/runs/52442317256), add `--originals "$archives"` to the first invocation below. Save the outer ZIPs as `ubuntu-24.04.zip` and `windows-2022.zip`. The default report distinguishes absence of those optional bytes from verification. Artifact expiration does not create new native evidence.

```bash
python3 -B tests/qualification/review.py --index-sha256 "$pin" --private "$pair" \
  --exercise --out "$trial/review.json"
python3 -B - "$trial/review.json" "$trial/host.json" <<'PY'
import json, sys
with open(sys.argv[1], encoding="utf-8") as source:
    row = json.load(source)["platforms"]["package-windows"]
with open(sys.argv[2], "x", encoding="utf-8") as target:
    json.dump(row, target)
PY
python3 -B tests/qualification/review.py --index-sha256 "$pin" --match "$trial/host.json"
```

The profile example extracts a measured Windows record to demonstrate the input format. For a deployment decision, compare a record independently collected on the intended system. `--match` checks exact fields and values. It performs no remote discovery. Partial rows, additional capabilities and unmeasured versions fail. A matching row still requires a separate review of [host resources](f4-support.md#f3-test-machines) and release authorization.

The final check must refuse this preview. Its diagnostic must name the unresolved decisions. A generic execution failure does not count.

```bash
if python3 -B tests/qualification/review.py --index-sha256 "$pin" --require-public 2>"$trial/refusal"; then
  exit 1
fi
grep -F 'publication withheld: distribution-license,' "$trial/refusal"
```

## Required before external distribution

The [policy](../tests/qualification/production.json) tracks seven unresolved decisions. This candidate is permanently private. Qualify a new immutable release and review the checks against its exact inputs. Do not edit the historical result to grant approval.

| Condition | Owner and closing evidence |
| --- | --- |
| Distribution license | Maintainers decide the rights for Fons, the SDK, templates and examples. Review the [dependency inventory](third-party.md), portable notices and any separately bundled tools, databases or container layers. |
| Name and origin | Maintainers establish control over module path, repository, registries, package names, update endpoints and recovery contacts. Verify canonical Go module sums from the intended origin with ordinary client settings. |
| Public API and retirement | SDK owners approve the [compatibility scope](f4-freeze.md), deprecation period and unsupported paths. Test the exact tagged public version with historical clients, plugin artifacts, schema transitions and rollback copies. |
| Production trust | Security operations provision distinct build and release approval authorities, authenticated time, independent trust roots, key backup, rotation, revocation, policy freshness and an auditable ledger. Exercise recovery without depending on the publication endpoint. |
| Release bytes and support | Release engineering produces the exact SDK, templates, programs, migration tools and any advertised installer or image. Repeat clean builds, install, startup, update, removal, dependency review and resource checks for each declared profile. Record reproducibility exceptions and approve their scope explicitly. |
| All declared targets | Platform owners verify identical dependency locks with A01–A12 and E01–E08 as applicable. Both ARM64 entries remain deferred. Preserve the original four-target requirement for the intended first release. |
| Physical recovery and keys | Operators restore and reconcile a real deployment backup in an isolated environment. Include driver-level durability, physical media and power faults, external writes, outstanding operations and retrieval of the matching key versions. |

## Build, approval and publication

1. **Prepare.** Assign a unique release ID, version and monotonic sequence. Record a clean full source commit, trusted build workflow and run, builder image, target, compiler including C toolchain, flags, SDK module, API and plugin locks, runtime and service versions, browser, tool versions, file-system assumptions and supported profiles. Reserve an unused immutable destination. Keep source archives, application selections and their hashes separate.
2. **Verify.** Use immutable dependencies. Scan the actual payload for secrets, absolute paths, private test databases, signing keys and unintended components. Attach exact dependency and license inventories, notices, migration prerequisites, limitations, retirement policy and test references. Include hashes, lengths and filenames for each artifact, the manifest schema and a SHA-256 of the canonical manifest bytes. Hash final signed executables after any platform signing. Never modify a published object in place.
3. **Approve.** Independently verify the outputs and compare to the last authorized release. Bind the manifest, index, support matrix, channel, purpose, previous approved digest, next sequence, validity interval and signers to a single approval. Verify distinct authorized principals and keys, a production-only namespace, a fresh revocation policy and trusted time. Missing inputs, revoked authority, stale sequence or a conflicting decision stop the transition. A test namespace cannot qualify.
4. **Stage.** Verify all bytes in a fresh private location, flush files and parent directory as applicable, then mark that set complete. Read the whole set again. Leave interrupted attempts isolated. Retain the previous release. Acquire explicit publication approval and use a compare-and-swap against the trusted prior sequence and digest to select the immutable set. If the response is lost, reconcile the ledger and remote selection before retrying. Confirm downloads against an independently pinned manifest before opening traffic.
5. **Operate.** Check minimum versions, CPU and memory headroom, available storage for both copies, grants, expected revisions and key access. Stop new work, drain and isolate writers. Preserve the original programs, signed objects, data, receipts, Web assets, configuration and activation history. Use [coordinated recovery](f3-recovery.md) where required. Upgrade a copy, test startup, denial, writes, receipts, old-client behavior and restart. Observe budget and error thresholds before switching traffic. Record operator, sequence, outcome and evidence digests without credentials.

## Withdrawal and recovery

Freeze distribution on a mismatch, leaked key, unauthorized change or unexpected writes. Revoke the affected trust, stop accepting the bad selection and identify exposed releases. Authenticate replacement trust separately. A withdrawal or restore is a new authorized decision with a higher sequence. Prevent stale publishers from selecting an earlier statement. Recheck the retained copy and its key versions. Reconcile all writes, events and external effects after the checkpoint before restoring traffic. Never promise lossless rollback from a stale copy. Preserve audit evidence and issue corrected instructions through the verified channel.

The [exercise](../tests/qualification/drill.py) uses two disposable Ed25519 keys against the measured manifest and review digests. It selects, withdraws and reselects the retained subject in memory. Fifteen refusal cases cover altered bytes, a wrong namespace, revoked or missing approval, reused keys, a public channel, changed release or index, time bounds, replay, skipped sequence, previous digest and invalid restore. No real key, ledger, deployment or clock service participates. Actual database rollback was tested separately. The [reviewer](../tests/qualification/review.py) contains no online publisher.
