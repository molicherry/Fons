# Fons 0.1.0-rc.1 • Private amd64 review

English | [简体中文](f4-quick.zh-CN.md)

Use only on a trusted, single-operator Linux or Windows amd64 machine. Obtain the archive SHA-256 from a separate trusted channel before extraction. Compare it with `sha256sum FILE` or `(Get-FileHash FILE -Algorithm SHA256).Hash`. Extract into a new private directory. Use a short local path on Windows. Keep `manifest.json` and the notices. The manifest maps every delivered file to its length and digest. It does not authenticate its own origin. No public release or production authority is granted.

## Developer kit

Keep `bin` and `share` together. Use the full path to this kit's `bin/fons` or `bin\fons.exe`. Install Go 1.26.0. In a writable directory run `fons doctor`, then `fons new inbox`. Enter `inbox` and run `fons doctor`, `fons test`, `fons dev --check`, `fons build` and `fons package`. The last command reports the digest for the ZIP in `dist`. Keep that digest separately. Use `fons help` to select another template. The supplied `examples/releasebook` project is also buildable with these tools.

## Runtime kit

No compiler, Node, database service or package registry is needed. Use the supplied `bin/fons-install` or `bin\fons-install.exe`. Run the following with absolute paths and the lowercase digest of the specific application ZIP. The runtime kit includes both revisions in `applications`. You can also install your own application ZIP.

```text
fons-install install --root DIR --package REV1.zip --sha256 DIGEST1
fons-install status --root DIR
fons-install upgrade --root DIR --expect CURRENT --package REV2.zip --sha256 DIGEST2
fons-install rollback --root DIR --expect CURRENT
fons-install run --root DIR
fons-install uninstall --root DIR --expect CURRENT
fons-install install --root DIR --expect CURRENT --package REV1.zip --sha256 DIGEST1
```

Use a fresh root on local disk, outside the kit. Replace `CURRENT` each time with `selection` from the latest status. Run one operation at a time. End stdin to stop. The ledger needs two different 32-byte random lowercase hex credentials in `FONS_INTAKE_TOKEN` and `FONS_REVIEW_TOKEN`. Use a trusted launcher and a private pipe. The first line is readiness. To list pending runs send `{"action":"query","name":"ledger.get","token":"REPLACE","data":{"state":"pending"}}` with the intake token. The ledger starts empty. Its decisions have no effect on CI or publication.

For the ledger's optional one-shot commands set `FONS_CALLER_TOKEN` through a private launcher to the authorized caller's token. Use `fons-install run --root DIR -- queue pending`, `show RUN_ID` or `audit RUN_ID` with the same prefix. Feed a bounded JSON array to `import` on stdin. See `examples/releasebook/observations.json` in the developer kit. A repeated identical row is skipped. Send one explicit decision to `review` with `run_id`, `expected_revision` set to `"1"`, `evidence_sha256` from the inspected record, `state` set to `confirmed` or `flagged`, and a nonempty `reason`. Keep emitted operation IDs for reconciliation.

Upgrade copies closed data into a new generation. Even opening the app may change the data digest and block rollback. Reconcile changes externally before an explicit override. Never delete locks or run programs from the generation store. Uninstall keeps data and configuration. For a reinstall use the exact removed ZIP. Back up the entire closed root and original packages independently. Limit the trial to 64 generations and 256 MiB per data copy. Review the full development, installation and pilot guides in the source repository before using real records.
