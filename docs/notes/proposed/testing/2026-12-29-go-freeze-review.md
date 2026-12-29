# Agent Note: Review the Go SDK freeze against the full module

Status: proposed

English | [简体中文](2026-12-29-go-freeze-review.zh-CN.md)

## Problem

The [preview checks](../../../f4-compatibility.md) measure a sparse private export. A Go module version also binds its content. The whole repository may have another sum and select another program in the same slot.

## Proposal

Keep the measured revision and original locks. Use the Go 1.26.0 module packager with the Git tree in a disposable workspace. Compile the old and current independent clients without replacements. Review AR01, AR06, AR09 and AR12 with A03, A06, A08 and E01–E08. Record a separate technical freeze decision for the measured source API and a decision on public stability.

Go 1.26.0 packaged the original `fea5bee` tree as 1,255 files and 201,217,375 expanded bytes. Of these, 195,440,495 belong to the evidence directory. Its full module sum differs from the private preview. Add a package-free nested module boundary at `docs/evidence` and verify a new Git pseudo-version. Require the new module to omit exactly that tree in addition to existing Go exclusions, preserve every product input and run under its own checksums. Keep evidence accessible through Git. Rebuilding revision 4 cannot authorize replacement. Test a subsequent application revision on a copy.

Provide the same pinned module and independent revision 4 template in a private source review ZIP. Reuse the original notices. Compare the two clean client builds, release manifest and application locks. The ZIP grants no publication rights and contains no prebuilt Host.

## Alternatives considered

A fresh export list alone cannot detect changes in behavior, module identity or executable selection. A new Go module or public protocol name would commit to an unreviewed distribution channel.

## Acceptance criteria

Verify the actual module checksum, compiled API, admission, original checksums in both directions, durable results, restarts and old-copy recovery on each amd64 OS. Reuse matching A and E observations. Detect unreviewed client or optional plugin changes and preserve both default CLI hashes.

## Risks

Producer names, public module origin, licensing and key custody remain independent decisions. Tests must isolate both sets of module files and leave the ordinary Go cache free of private archives.
