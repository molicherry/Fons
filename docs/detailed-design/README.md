# Fons Detailed Design Delivery Index

English | [简体中文](README.zh-CN.md)

Version 0.2, updated 2026-12-23. This draft covers the wider release design. For measured implementation scope see [F1 SQLite](../f1-acceptance.md) and [F2a processors](../f2a-acceptance.md). Public SDK contracts remain open.

This delivery covers architecture and detailed design: maintain overall boundaries, define cross-module contracts, specify subsystem designs and objective acceptance criteria, and revise them from implementation feedback. A later implementation team builds the framework, F0 risk prototypes, tests, and releases. Design covers the entire first-release architecture. Implementation may proceed in stages, but a stage must not invent public conventions incompatible with later modules.

## 1. Delivery assessment and reading order

The previous main design, implementation plan, and engineering rules established a shared direction, but did not constitute a complete specification for independent development and acceptance. This directory, architecture constraints, and acceptance specification add interfaces, fields, sequencing, failure outcomes, and assessment criteria. They are reviewable designs, not already running capabilities.

This edition supports development-task breakdown, implementation within specified contract boundaries, and writing acceptance tests. Concrete contracts now cover core state machines, single-database commits, errors/idempotency, and management protocols. Wasm/Web and auxiliary-source feasibility first follow the specified prototypes. The project still cannot be labelled “public interfaces frozen and complete release acceptance ready to pass.” Section 4 lists outstanding exact versions, resource targets, licensing, and runtime evidence. Testers derive expectations from the specification, not from actual implementation output.

| Order | Document | Sole responsibility |
| --- | --- | --- |
| 1 | [Project design](../design.md) | Scope, technology direction, overall protocols, stages, first-release support targets |
| 2 | [Architecture constraints and common contracts](../architecture-constraints.md) | AR01–AR12, directory dependencies, identity/errors/retries, global atomic boundaries and change rules |
| 3 | [Core and F1](core.md) | Host, modules, control storage, invocation commits, local management, minimal business flow |
| 4 | [Processing plugins and artifacts](plugins.md) | Manifest, processor/v1, read-only imports, installation/activation, resource constraints |
| 5 | [Web and UI plugins](web.md) | Contribution manifests, shared runtime, API, subscriptions, old-page/cache compatibility |
| 6 | [Data sources and durable execution](data-execution.md) | Multi-source capabilities, PG/Redis, tasks/events, migrations, coordinated recovery |
| 7 | [Acceptance specification](../acceptance-spec.md) | A01–A12 fixtures, triggers, expected outcomes, evidence, F0 experiments |
| 7a | [Contract attachments](../contracts/README.md) | JSON Schema, control/durable-execution DDL, fixed messages and positive/negative examples; maintained with the prose |
| 8 | [Implementation plan](../implementation-plan.md) | Development batches and exit conditions for implementers |
| 9 | [Engineering rules](../development.md) | Recording, checks, and delivery rules for all contributors |

The directory tree in main-design §12 alone is not the complete detailed design. Directories explain ownership; interfaces/data contracts explain cooperation. Decision notes preserve tradeoffs rather than forming another current interface specification. Test reports record actual results without changing expected behavior.

## 2. Design status and handoff criteria

Assess each subsystem separately. Completing one does not make the entire project's detailed design complete. All subsystems in this delivery are **draft delivered**, with no claim that interfaces are frozen or functional acceptance has passed.

| Status | Meaning | Entry conditions |
| --- | --- | --- |
| Draft delivered | Substantive, reviewable text with open decisions listed | Fields/interfaces/sequencing/failure handling and corresponding acceptance can be reviewed |
| Ready for implementation handoff | Implementers need not decide semantics that affect other modules | All checks below are satisfied, blocking design issues for the scope are closed, and the exact document version/commit is recorded |
| Compatibility baseline frozen | External version commitments apply; future changes follow compatibility rules | Actual evidence exists for relevant prototypes/independent compatibility examples, and affected designs have been revised |
| Implemented / accepted | Runtime facts maintained separately | Implementers/testers provide versions, environments, commands, and evidence; design status cannot imply this |

Implementation-handoff checks:

1. Define input/output fields, required/optional values, defaults/nulls, size bounds, and error/cancellation/retry semantics. Cross-module interfaces do not give the same name different meanings.
2. Define data owners, keys/unique constraints, revisions, migrations, transaction domains, isolation, and concurrency protection. Field Schemas and positive/negative examples are complete.
3. Define normal, rejected, timed-out, unknown-commit, restart, and recovery sequences. Every durable state has entry conditions and subsequent actions.
4. Define package dependencies, shared-resource ownership, and public/internal boundaries. Implementers must not improvise cross-module authorization or transaction rules.
5. Expected acceptance outcomes, including negative outcomes and durable state, follow from the specification. Implementation output alone is not the oracle.
6. Close decisions that block the current scope. Remaining decisions explicitly restrict affected combinations instead of implicitly weakening global invariants.

This gate does not prescribe every private function or internal algorithm, nor require all F3 runtime acceptance before any development begins. Experiments that determine interface feasibility may run first; affected contracts remain unfrozen until evidence arrives. Unrelated design and implementation may continue.

## 3. Project-wide design sequence and responsibilities

| Design batch | Architecture/design owner delivers | Implementation/test team returns | Downstream effect |
| --- | --- | --- | --- |
| D0 Global boundaries | AR constraints, package dependencies, identity/error/transaction/compatibility rules, experiment specifications | Reproducible reports of infeasible or contradictory conventions | All modules share one common baseline |
| D1 Core | F1 interfaces, control model, SQLite behavior, state machines, management/business flow | SQLite/PG barriers, platform locks/channels, commit/recovery prototype evidence | Close assumptions affecting Host/Go SDK |
| D2 Plugins and Web | Artifacts, ABI/imports, contribution manifests, API/subscriptions, independent-release contracts | Real Go guests, independently built UI plugins, cancellation/resource measurements | Close ABI/Web SDK freeze blockers |
| D3 Multi-source execution | Source capabilities, fencing, task/event and recovery contracts | Real PG/Redis, concurrent redelivery, unknown outcomes, recovery evidence | Close blockers for multi-source/durable-execution combinations |
| D4 Release design review | Support/compatibility matrix, upgrade/rollback boundaries, evidence-coverage review | Native runs on four targets, fixed-load results, complete recovery, licensing inventory | Determine which support claims may enter a release |

This delivery establishes D0–D3 text and D4 acceptance/release constraints; it does not mean those batches meet runtime gates. Set cross-module contracts first, deepen subsystem designs, then make focused revisions from feedback. Design should not discover the whole architecture incrementally behind the first piece of code.

The architecture owner resolves cross-module conflicts and revises designs. Implementers choose internals that preserve contracts; testers organize tests while preserving expected outcomes. If an assumption fails, submit actual inputs, results, and impact. A design change updates both specification and cases; do not change test expectations merely to pass the current implementation.

## 4. Open items and closure requirements

These are explicitly missing inputs, not approved defaults. Subsystem documents may list additional local issues. Record conclusions/evidence here when closing an item and update its owning detailed design.

| ID | Missing input | Responsibility and closure evidence | Blocking scope |
| --- | --- | --- | --- |
| O01 | Exact dependency versions, minimum OS, native environments for four targets | Implementers supply dependency lock, devices/runners, native smoke tests; architecture owner assesses compatibility | Platform claims and driver/ABI compatibility freeze; protocol review may proceed |
| O02 | Core/SDK distribution license and dependency-license inventory | Maintainers choose distribution license; implementers verify locked-version licenses | Distribution and importing code with unclear licenses |
| O03 | Runtime evidence for SQLite locks/transactions and PG ownership | Implementers return multi-connection, process-exit, unknown-commit results under F0/A01/A03/A05 | Ownership acceptance and support claims relying on it |
| O04 | Actual Go/WASI toolchain, import signatures, cancellation feasibility | Implementers supply real Go guests and relevant four-target results under F0/A06 | Four-target processor/v1 qualification and public guest SDK freeze |
| O05 | Shared React runtime and independent-build feasibility | Implementers provide two independent plugins, subpath/old-page results under F0/A08 | Web SDK, build templates, runtime-version combination freeze |
| O06 | Numeric resource/latency/retention budgets and business-load targets | Design owner sets representative targets; implementers register thresholds/environment before measuring, then provide results | Performance/capacity acceptance and concrete release configuration handoff; thresholds cannot be chosen after measuring to produce a pass |
| O07 (design attachments delivered) | Schema/DDL/fixed-vector consistency with prose in actual toolchains | Machine representations/examples are provided; implementers build matching parsers/migrations/SDKs and report positive/negative and cross-language results; architecture owner reviews differences | Compatibility freeze for parsers, durable formats, SDKs; attachments are not runtime proof |
| O08 | Auxiliary-source fencing, Redis fact durability, recovery-combination feasibility | Implementers return A09/A10/A11 evidence; sources without barriers use maintenance-window takeover | Automatic takeover, Redis fact storage, corresponding recovery claims |
| O09 | Complete coordinated restore, four-target durable file publication, key recovery | Implementers/testers run A07/A11/A12; architecture owner reviews mismatch/rollback boundaries | F3/F4 completion and release/recovery support claims |

This delivery supplies design-determined Schemas, durable constraints, management protocols, digests, and expired-key recognition rather than leaving implementers to invent them independently. Structural checks close representation issues only. Actual Go/database/browser compatibility still needs O07 implementation evidence. Document authors cannot infer a pass for other unverified items.

F0 now has [executable prototype entries and case-level evidence collection](../f0-prototypes.md). The Go/PG/Wasm/browser results address selected Linux candidate combinations; the prototype record does not close these items wholesale. Native Windows arm64, minimum-version qualification, the distribution-license decision, and formal SDK/platform acceptance remain open.

For the current amd64 product scope, [F2a acceptance](../f2a-acceptance.md) records the Go 1.26.0 / wazero v1.12.0 [processor/v1 wire freeze](../processor-v1.md) on Linux and Windows Server 2022. [Coordinated recovery](../f2a-recovery.md) covers one SQLite store and its local artifacts. O01, O04 and O09 remain open for the wider four-target, SDK and recovery commitments.

## 5. Traceability and delivery record

Traceability follows main-design scope → AR invariant → subsystem contract → A ID and detailed case → implementation version/test entry → actual evidence. New requirements first identify changes to existing constraints instead of becoming ownerless tasks.

| Acceptance scope | Main detailed design | Related constraints |
| --- | --- | --- |
| A01–A02 | Core | AR01, AR02, AR03, AR08 |
| A03–A05 | Core; plugin/data-source refinements | AR03–AR07, AR11 |
| A06–A07 | Processing plugins and artifacts | AR05, AR09, AR10, AR11 |
| A08 | Web and UI plugins | AR05, AR09, AR10 |
| A09–A10 | Data sources and durable execution | AR02–AR07, AR10, AR11 |
| A11 | Core; data sources/durable execution; artifacts | AR01, AR03, AR09, AR11 |
| A12 | All; acceptance specification | AR10, AR12 |

This delivery record covers document changes, cross-checks, and repository-policy validation only. There is no executable framework test entry or functional/performance/platform report. Existing Notes CI verifies note structure and historical integrity within its stated scope; it does not prove architectural consistency or passing A01–A12.
