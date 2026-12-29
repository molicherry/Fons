# Agent Note: Repair F1 admission, persistence, and repository boundaries

Status: implemented

English | [简体中文](2026-11-07-f1-acceptance-gaps.zh-CN.md)

## Problem

Review of the first headless application found that migration errors can reopen admission, offline retries can falsely report success, cancellation can strand registered operations, and bootstrap/database path collisions can create an unusable application. The command interface also exposes an unrestricted SQL transaction and does not retain complete read dependencies. Windows amd64 has only cross-build evidence. These affect AR02–AR05, AR08, AR10–AR12, CORE-03/07/08/09, A01-02, A02-04/05, A03-01/04, A04-04, A05-03 and single-store A11.

## Decision

Internal storage errors now remain intact until admission decisions finish. Maintenance now returns durable operation states rather than inventing success. Canceled, unapplied management requests are finalized with an independent bounded cleanup context. Initialization and restoration reject bootstrap/database/sidecar aliases before creating storage.

Replaced SQL-bearing business command inputs with composition-bound owner repositories. Host-owned read sessions retain actual constraining reads and verify them in the same short write transaction before invoking owner writes. Dependency validation covers record absence and collection predicates as well as row revisions; a command plan cannot drop captured evidence. Keep raw SQL in trusted repository implementations and framework storage adapters, without claiming hostile-native-code isolation or publishing an SDK.

Added negative regressions and a Windows amd64 native CI job with platform behavior tests. Retain native Windows as not-run until executed; both ARM64 targets remain deferred under the maintainer's instruction. Bilingual acceptance mappings and retained evidence accompany the change.

## Alternatives considered

Keeping raw SQL and trusting each command to remember dependencies is smaller but fails the explicit owner/dependency acceptance contracts. Parsing arbitrary SQL to enforce table ownership is brittle; bind typed repositories and capture reads at their query boundary instead. Treating every canceled operation as pending avoids extra writes but leaves accepted requests without progress; bounded diagnostic finalization gives a truthful terminal state when desired was not committed. Cross-compilation remains useful but cannot establish native Windows behavior.

## Verification

The new SQLite regressions verify that migration uncertainty closes admission; failed/pending offline replays keep their actual states. Cancellation after registration cannot leave a permanently staged request. Colliding paths fail before creating a database. A changed constraining B rejects an old A plan, while unrelated writes proceed outside computation; owner code receives only authorized repository capabilities. Native Windows checks cover pipe frames, exclusion, identity, publication and shutdown, with execution gaps reported separately. Race tests, vet, builds, note checks and retained source/log hashes pass for the executed platform.

## Consequences

Repository changes touch command fixtures and backup/schema validation and must retain atomic receipts and short transaction behavior. Native Windows cannot be executed on the current Linux machine; supplying CI is a deliverable, not passing platform evidence. New internal interfaces remain unfrozen.

## Verification results

`npm run verify:f1 -- --go /workspace/work/toolchains/go/bin/go` passed 296 test/subcases with race enabled, zero failures/skips, vet, Linux amd64 build, Windows amd64 program build and cross-compilation of every Windows test package. The retained run is selected by [the evidence index](../../../evidence/f1/index.json). Manual real-CLI checks also confirm failed migration replay remains failed and five bootstrap/storage collisions are rejected before creating files.

The final review additionally repaired domain-writer borrowing: previously obtained writers now expire when `Command.Commit` returns, before the Host saves its receipt. A before-commit regression rejects late writes and checks matching facts/receipts. `sqlite.FileURL` corrects Windows drive URI authority and escaping; portable drive vectors and real special-character SQLite/snapshot paths pass on Linux.

Windows native execution remains **not-run**: its entry was run on Linux and correctly returned exit 2 / blocked. A supplied CI job and cross-build do not close A02-05/A04-04/platform native acceptance. ARM64 remains deferred. This record covers delivered fixes and test infrastructure, not completion of that pending runtime acceptance.

Pre-commit verification on 2026-11-12 removed a trailing blank line in embedded migration SQL and refreshed the full run and manual CLI evidence; all 296 test/subcases and five checks passed again. Previous evidence is retained.

The first remote CI attempt also exposed a pre-existing F0 workflow parse error: runner.temp is unavailable in job-level env. Its three temporary paths now come from RUNNER_TEMP in an early step via GITHUB_ENV; the F0 experiment code and historical verdicts are unchanged.

Native Windows first execution passed all required pipe/ACL/workflow cases but found a backup-test expectation comparing a canonical lowercase path to the original spelling. The expectation now uses the same canonicalization as production. Windows checkout also converted source bytes to CRLF, so repository text now explicitly uses LF via .gitattributes (captured by both evidence runners), keeping embedded migration SQL and source digests stable across operating systems. This changes neither the storage schema nor the acceptance thresholds.

Remote verification on 2026-11-12 is now complete for the current amd64 scope: [F1 CI 43073428294](https://github.com/molicherry/Fons/actions/runs/43073428294) passed Linux 296 and Windows Server 2022 native 279 test/subcases, with zero failures/skips and all five mandatory Windows cases. Raw reports, source digests and artifact provenance are retained by the evidence index, pinned to b5f5712. The earlier Windows not-run statements above describe the local-only validation stage. [F0 CI 43073428018](https://github.com/molicherry/Fons/actions/runs/43073428018) also passed its actual Linux experiments while preserving linux=passed/global=blocked for the deferred Windows arm64 case.
