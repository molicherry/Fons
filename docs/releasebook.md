# Releasebook • Local acceptance ledger

English | [简体中文](releasebook.zh-CN.md)

[Releasebook](../pilots/releasebook) is the first operational Fons application pilot. It records observations of `molicherry/Fons` workflow runs and lets an operator classify the evidence for each one. It cannot decide or trigger publication. It does not access GitHub, fetch artifacts, store API keys or migrate Talus data. A trusted collector must verify the source before submitting anything.

## Start a private ledger

Use [the runtime kit](f4-quick.md) and the [installation procedure](f4-install.md). For a fresh start install revision 2. To rehearse a migration, install revision 1, import observations and upgrade to revision 2. Use the same root and keep the original ZIPs.

Provide distinct random 32-byte lowercase hex values for `FONS_INTAKE_TOKEN` and `FONS_REVIEW_TOKEN` through a trusted local launcher. These process secrets define two roles for the life of the Host. For operator commands the launcher also sets `FONS_CALLER_TOKEN` to the caller's credential. Never put a token in arguments, source, receipts or a console transcript. A deployment owner controls the process and can supply both secrets. The pilot demonstrates role enforcement inside the Host. Independent human approval would need an external identity authority.

The runtime accepts one operator command per invocation. Replace `DIR`, `ID` and the executable path. The examples use shell redirection. A Windows operator can pipe UTF-8 JSON into `fons-install.exe`.

```sh
fons-install run --root DIR -- import < observations.json
fons-install run --root DIR -- queue pending
fons-install run --root DIR -- show ID
fons-install run --root DIR -- review < decision.json
fons-install run --root DIR -- audit ID
fons-install run --root DIR -- queue confirmed
```

- **Intake** accepts an array of 1–128 observations within 65,536 bytes. See the [real input format](../pilots/releasebook/observations.json). Each workflow needs a run ID, name, full commit, conclusion, 1–16 distinct job IDs and up to 16 artifact descriptors. Use decimal strings for IDs. Use lowercase SHA-256 hex for the original Actions ZIPs. Do not submit logs, credentials or customer records.
- **Queue and detail** are available to both roles. Each `queue` page contains up to 20 rows in run ID string order. Supply the last ID as a second argument for the next page. Choose `pending`, `confirmed` or `flagged`. Inspect `show ID` before making a decision. Its `evidence_sha256` identifies the entire normalized observation, distinct from individual artifact digests.
- **Review** requires the reviewer credential. Use a JSON object like the one below. Replace the digest and reason after your own verification. A failed or cancelled workflow can only be flagged. The submitted version and digest must match the pending record. A second decision under a new ID fails. No source observation is rewritten.

```json
{
  "run_id": "52442317141",
  "expected_revision": "1",
  "evidence_sha256": "REPLACE_WITH_THE_OBSERVATION_DIGEST",
  "state": "confirmed",
  "reason": "Matched public workflow metadata"
}
```

### Recovery and integration

The importer validates the array first. Each run commits independently. Exact repeats are skipped, including previously reviewed runs. A different observation under an existing run ID stops the batch. Resolve the discrepancy externally, then retry the unchanged rows. Never assume that a failed batch wrote nothing.

A write emits a JSON line with the allocated operation ID before submission, then the receipt. On a lost reply, check `audit ID` and reconcile the original receipt. The retry window is 24 hours. Run without application arguments for the [private JSON pipe](f4-tools.md). Its command names are `ledger.intake` and `ledger.review`. The corresponding queries are `ledger.get` and `ledger.audit`. A single record and receipt use `{"run_id":"52442317141"}` as the target. The list query takes `{"state":"pending"}` and optionally `after`.

The [repository](../pilots/releasebook/repository.go) owns the SQLite schema. Revision 2 appends the queue index. The write checks state, digest and version in the same transaction as the audit event and receipt. Each accepted run has one intake event and at most one review. No background retention policy deletes these records. Archive according to local policy and the installer limits. Keep the application offline during maintenance.

To develop the [independent Go module](../pilots/releasebook/go.mod), copy the project outside the framework and run `fons doctor`, `fons test` and `fons package` as in the [developer guide](f4-tools.md). The [native checks](../tooling/operations.py) build both revisions, import the previous F4 observations, compare receipts across upgrade and restart, check the queue plan and verify SQLite integrity. Test decisions and real metadata review use separate private roots.
