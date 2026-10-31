# Agent Note: Organize Detailed Design and Independent Acceptance Around Shared Contracts

Status: proposed

English | [简体中文](2026-10-30-detailed-design-contracts.zh-CN.md)

## Problem

The main design establishes the architecture direction and safety invariants, and the implementation plan gives the development order, but interfaces, durable state, and fault acceptance need more detail. Developers might fill in different cross-module conventions, while testers might infer expected results from implementation. The current delivery responsibility is architecture stewardship and detailed design; later implementation teams perform framework development, prototypes, and acceptance execution.

## Proposal

Retain the main design as the overall baseline and add cross-module architecture constraints, subsystem detailed designs, an acceptance specification, and an index of design delivery status. First unify identity, dependency direction, authorization, transactions, and error semantics; then detail kernel, plugin, Web, multi-source, and execution contracts. Record design drafts, implementable contracts, frozen compatibility baselines, and actual runtime evidence separately. Completed documentation does not mean the framework is implemented.

Architecture decisions and acceptance scenarios use stable IDs and reference documents that actually exist. No tool-specific adapter files, framework code, or risk prototypes are added. Undecided versions, resource budgets, and prototype outcomes identify their impact and closure criteria; open items must not implicitly become promised capabilities.

The current body is organized through the [architecture constraints](../../../architecture-constraints.md), [detailed design index](../../../detailed-design/README.md), [contract attachments](../../../contracts/README.md), and [acceptance specification](../../../acceptance-spec.md). Schemas, DDL, and fixed inputs/outputs are design deliverables, not production validators, executed migrations, or runtime test results.

Cross-review found that an old transition request for an attached source could arrive late and overwrite the new epoch. The design therefore adds a stable owner_lineage and a monotonic owner_term allocated by the primary database. Target sources atomically reject older terms, while rollback restoration explicitly creates a new lineage only in a maintenance window. Host_epoch remains an equality-only identity; random values are not ordered. Event delivery also gains claim recovery and CAS protection for late ACKs. Ordered events use an independent continuous sequence rather than a potentially discontinuous business revision as their delivery sequence.

## Alternatives considered

Adding every interface and case to the main design would reduce file count, but mix overall boundaries, implementation detail, and acceptance results, making independent maintenance difficult. Adding only document templates and task lists would be easy to start, but would not remove cross-module contract ambiguity. The chosen organization separates substantive designs by stable responsibility and uses one index for gaps and constraint sources.

Using shutdown maintenance takeover for all attached sources could avoid old-transition races but would narrow the existing PG recovery direction. Sources supporting conditional updates and transaction barriers use monotonic terms; others retain maintenance takeover. This protocol adds recovery-lineage management cost and must be validated with delayed old-transition and rollback-mismatch cases, not only normal takeover.

## Acceptance criteria

- The overall design, architecture constraints, subsystem contracts, acceptance specification, and engineering rules have clear responsibilities and valid links.
- The design covers the complete first-release architecture. Shared boundaries between F1 and later subsystems are consistent, and every existing A01–A12 scope has acceptance detail or an explicit open item.
- Unfinished work explicitly blocks the relevant design handoff or contract freeze. It does not claim passed functional, performance, or platform acceptance.
- Check notes, relative links, and diff formatting, and review consistency of key protocols. No framework tests are run in this change.

## Risks

Without runtime evidence, F0 prototypes may still invalidate detailed interfaces, especially Wasm imports, shared React, and cross-platform persistence. The design must permit evidence-based revisions while retaining compatibility-impact records. Architecture constraints cannot replace code review, real-database tests, or release evidence.

## Verification

Design attachments were checked on 2026-10-31. Python jsonschema 4.26.0 checked four Draft 2020-12 schemas, six file examples, and ten additional direction/invalid-structure variants. SQLite 3.53.1 created the 28 tables from both design DDL files in memory, checked foreign-key definitions, and verified three rejection cases for fractional terms and incomplete nullable tuples. Three request-digest vectors and management-frame byte lengths passed; 138 local Markdown references existed; 57 unique acceptance cases covered A01–A12. The fixed business contract version and vectors were synchronized to 1.0.0.

Ran `npm run verify-notes -- --base 0a56ee711cfb2f1a646b6073141a9b35f44f46ba` and `git diff --check`. The note checker was not modified, and its regression tests are not treated as framework acceptance for this change. PostgreSQL DDL received a design review only and was not executed against real PG. No Host, Wasm, browser, fault, performance, or platform tests ran. The proposal remains proposed: architecture and protocols have been designed, but the framework is not implemented.
