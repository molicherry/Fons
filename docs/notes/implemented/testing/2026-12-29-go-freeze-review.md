# Agent Note: Review the Go SDK freeze against the full module

Status: implemented

English | [简体中文](2026-12-29-go-freeze-review.zh-CN.md)

## Problem

The [preview checks](../../../f4-compatibility.md) measure a sparse private export. A Go module version also binds its content. The whole repository may have another sum and select another program in the same slot.

## Decision

Keep the measured revision and original locks. Use the Go 1.26.0 module packager with the Git tree in a disposable workspace. Compile the old and current independent clients without replacements. Review AR01, AR06, AR09 and AR12 with A03, A06, A08 and E01–E08. Record a separate technical freeze decision for the measured source API and a decision on public stability.

Go 1.26.0 packaged the original `fea5bee` tree as 1,255 files and 201,217,375 expanded bytes. Of these, 195,440,495 belong to the evidence directory. Its full module sum differs from the private preview. Add a package-free nested module boundary at `docs/evidence` and verify a new Git pseudo-version. Require the new module to omit exactly that tree in addition to existing Go exclusions, preserve every product input and run under its own checksums. Keep evidence accessible through Git. Rebuilding revision 4 cannot authorize replacement. Test a subsequent application revision on a copy.

Provide the same pinned module and independent revision 4 template in a private source review ZIP. Reuse the original notices. Compare the two clean client builds, release manifest and application locks. The ZIP grants no publication rights and contains no prebuilt Host.

## Alternatives considered

A fresh export list alone cannot detect changes in behavior, module identity or executable selection. A new Go module or public protocol name would commit to an unreviewed distribution channel.

## Verification

The [decision](../../../f4-freeze.md) freezes the exact measured source contract. Public stability is withheld. Go's ZIP validator counted 663 eligible files and 5,991,259 expanded bytes for [`9b3845b`](https://github.com/molicherry/Fons/commit/9b3845b410348bfcbab241ab9efb6b8b04b43d00). Go rejected the historical sparse and full lock substitutions in both directions with the two actual sums. The new full version and each external application's own locks resolved in separate caches.

[Debian](../../../evidence/f4/amd64-review-20261229/debian.json) and [the two hosted jobs](https://github.com/molicherry/Fons/actions/runs/52442317256) matched the 57/20/19 compiler entries. Host and API race tests passed three times with and without Web on Linux. Each native environment exercised five independent headless tests and six Web-tagged tests. Both full revision 4 replacements were refused. A temporary revision 5 replayed the old receipt on a copy, accepted a new write and reopened. The preserved copy still had the original single receipt.

[`19abb71`](https://github.com/molicherry/Fons/commit/19abb71f326a94add0818b7859b202e560ef1ec6) reproduced the [private kit](../../../f4-sdk-kit.md) in an independent checkout. The 2,712,746-byte ZIP has SHA-256 `4dcf737b55dcbd77c007f4528bc8aa9708a37c966732c35d76c2665139d53bf5`. Both guides contain the same commands. The extracted template ran in a path with spaces and reproduced both Debian program digests. The original program, data selection and dependency locks remain unchanged.

## Consequences

During handoff, keep the outer kit digest independent of the Go content sum. The checker rejected a valid, equal-size ZIP with one byte changed in the template lock. The original kit verified and reproduced the locked client builds on the final test revision.

Producer names, public module origin, licensing and key custody remain independent decisions. Tests must isolate both sets of module files and leave the ordinary Go cache free of private archives.
