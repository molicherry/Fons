# Fons Engineering and Decision-Note Rules

English | [简体中文](development.zh-CN.md)

Version: 0.4. Updated: 2026-10-31.

These rules apply to every repository contributor, regardless of development tool or skill installation location. Developers and their automation share responsibility for following them. The method draws on write-notes-like-deepseek but uses Fons-specific rules and validation; full compatibility with upstream scripts is not promised.

## 1. Responsibilities of the records

The [project design](design.md) defines architecture and scope; [architecture constraints](architecture-constraints.md) define cross-module invariants; [detailed designs](detailed-design/README.md) refine interfaces, persistence, and failure protocols; the [acceptance specification](acceptance-spec.md) defines observable outcomes; and the [implementation plan](implementation-plan.md) defines delivery batches. Decision notes explain why a choice was made, real alternatives rejected, costs, and evidence. They are not chat transcripts, task logs, or duplicate specifications.

Design adoption and implemented functionality are different facts. Describe unimplemented architecture in the design or proposed notes. It may say “design adopted; implementation unverified,” but that does not justify `implemented` status. Process/tool rules themselves may be `implemented/process` once delivered and checked; that status applies only to the process.

## 2. When a note is needed

Search existing records before creating or updating a note for public behavior, module boundaries, cross-file contracts, authorization/transaction invariants, persistence/network/configuration formats, toolchains, test strategy, or tradeoffs likely to be misunderstood later.

Spelling, formatting, and mechanical changes without behavioral effects usually need no new note. CRUD, a single-file fix, or a dependency patch is not automatically exempt: changes to authorization, compatibility, atomicity, deletion semantics, or other material behavior are assessed by their actual impact. Keep affected paths and symbols in existing active notes accurate even for small changes.

Not every commit needs a note. Update the existing note when its core decision and reasoning remain valid. When the decision reverses, create a new record, preserve the earlier reasoning, and state the replacement relationship. Include only real alternatives: explain their strengths and applicable conditions before why they were rejected. Do not invent alternatives to meet a count.

## 3. Paths and states

English notes use `docs/notes/<state>/<class>/YYYY-MM-DD-topic.md`; Chinese notes use `YYYY-MM-DD-topic.zh-CN.md` in the same directory. Each note must have both files with matching status. `docs/notes` is shared project documentation, independent of tools. Create only directories in use; do not maintain a central note index.

States are proposed, implemented, rejected, and archived. Classes are feature, bug-fix, simplification, architecture, process, and testing. Classification helps search; it does not measure value by file count or added code. Simplification narrows an existing capability without expanding it; new structural tradeoffs belong under architecture.

- proposed: intended work or an adopted but undelivered design, with problem, proposal, actual alternatives, acceptance criteria, and risks.
- implemented: delivered facts, with problem, decision, actual alternatives, benefits/costs, and verification. Distinguish validated conclusions from limitations; do not present pending work as implementation.
- rejected: preserve a proposal and its rejection only when it helps prevent repeating a mistake.
- archived: a historical snapshot fully superseded and no longer governing the current implementation. Still-valid security, ownership, and compatibility boundaries remain active.

The filename date is the valid YYYY-MM-DD date first proposed. Topics use lowercase English, digits, and hyphens. Bodies are English or Simplified Chinese according to the filename; code, terminology, and machine-recognized fields retain their required forms. Maintain both versions in the same change with identical contract identifiers, state, and facts. Repair relative links when moving notes. Note files and directories must not be symlinks.

## 4. Workflow and authorization

Read the rules, affected design sections, and active notes before relevant work. When needed, first write a proposed draft sufficient to guide implementation, then continue under existing task authorization. The note process does not create a mandatory wait for user confirmation on every change.

Check repository/tool evidence before asking for facts that can be found independently. Ask only when authorization is missing, key goals conflict, or a maintainer must decide an unresolved choice. Do not ask again for already authorized decisions. External publication and destructive operations still follow project and session authorization boundaries.

Deliver implementation, evidence, and note-state updates together. For partial completion, separate delivered and pending scope instead of marking the entire proposal implemented. Changes to design principles update the main design and affected acceptance items.

Report design delivery separately from implementation. Design tasks cover scope, interfaces/Schemas, data/transactions, state/recovery, acceptance expectations, and open items. They do not require the designer to develop prototypes or framework code. Implementers supply actual prototype inputs, environments, and outcomes; the architecture owner revises affected contracts. Missing design work cannot all be labeled “awaiting implementation validation.”

Cross-module contract changes identify affected AR constraints, detailed designs, and A-numbered cases; synchronize fields, examples, compatibility, and migration impacts. Reconcile conflicting current specifications rather than selecting the more permissive one. Private implementation choices that do not change contracts need no separate architecture document. Design review creates no repeated-confirmation procedure.

## 5. History and corrections

For partial replacement, keep both still-applicable notes active and cross-link them. For complete replacement, transfer useful reasoning, limitations, and evidence gaps, fix inbound links, then archive the old note. Ordinary maintenance does not alter archived bodies. Correct historical factual errors through a new erratum rather than rewriting history to suggest it was always correct.

Archive hashes and manifests detect accidental changes; they are not signatures and cannot stop someone authorized to change the checker, baseline, or workflow. Comparison with a trusted baseline, review, and merge rules protect history together. Matching the current files to the current manifest alone is insufficient.

Ordinary freeze rules do not prevent necessary removal/redaction of secrets, personal information, or legally removable material. Follow maintenance procedures and record nonsensitive reasons and authorization. Shared-history rewrites and remote deletion require appropriate authorization. Do not hide changes by silently recomputing hashes.

## 6. Checks and actual guarantees

Run the repository's unified note check before committing. CI checks directories, states, required sections, relative links, and archive integrity. Review must still judge which changes need notes, whether alternatives are real, whether implementation conforms to design, and whether evidence is sufficient.

Section 9 defines the exact checks and commands. A CI configuration does not prove successful execution or a required branch check. Only a successful check configured as required in merge rules may be described as a merge gate; direct pushes, default permissions, and administrator bypass remain explicit limitations.

Human and automated contributions follow the same standards. Users must make their tools read the documentation. The repository cannot guarantee automatic discovery or compliance; all deliveries undergo common checks and review.

## 7. Boundaries of project rules

The project maintains these shared components:

| Component | Responsibility |
| --- | --- |
| docs/development.md | Engineering and decision-note rules |
| docs/CONTRIBUTING.md, root AGENTS.md, and their Chinese versions | Contribution guide and development index |
| docs/notes/ and note templates | Decisions, actual tradeoffs, and evidence |
| Repository checker, PR template, and CI | Mechanically checkable requirements and semantic review entry points |

The project maintains no tool-specific rule files, client compatibility matrix, or skill wrappers and requires no particular harness. Supplying shared rules to a tool belongs to its user's environment configuration, not the project's support commitments.

Entry points locate rules rather than replace them. The checker validates deliverable structure/integrity rather than guaranteeing tool behavior. Neither requires identifying the contributor's development tool.

## 8. Note format and archiving

Machine-recognized headings and fields remain English; body prose follows the file's language. The first three lines are `# Agent Note: Title`, a blank line, and `Status: state`; the fourth is blank. Rejected notes use `Status: rejected — reason`.

| State | Required level-two headings, in order | Template |
| --- | --- | --- |
| proposed | Problem, Proposal, Alternatives considered, Acceptance criteria, Risks | [Proposal](templates/notes/proposed.md) |
| implemented | Problem, Decision, Alternatives considered, Consequences | [Implemented](templates/notes/implemented.md) |
| rejected | Retain proposed structure; put rejection reason in Status | [Rejected](templates/notes/rejected.md) |
| archived | Retain implemented structure and Status: implemented; insert Archived: YYYY-MM-DD immediately after Status, then a blank line | Move the superseded implemented record |

Each required section appears once and has content. HTML comments do not count as content. Optional sections may record mechanisms or evidence. Implemented/archived records must not retain planning headings such as Proposal, Plan, Migration plan, or Acceptance criteria. Valid structure does not prove truth: template instructions are not completed decisions.

If a necessary decision had no actual alternative, explain that and why; no quota applies. Prefer runnable commands, affected files, and observations for evidence. Mark checks not performed explicitly.

Ordinary archiving proceeds as follows:

1. Confirm the old decision is fully superseded and the new note carries necessary reasoning/limitations. Identify the pre-change Git commit.
2. Run the check against that baseline to confirm existing archives/manifests are intact. A damaged manifest is not an empty initial manifest.
3. Move both language files from implemented to the same class under archived. Preserve their original date, add only the required Archived line, and repair active inbound links. Record replacement relationships in the new note.
4. Hash each archived file's raw bytes with SHA-256 and add its own entry to archived/manifest.json files. Never change existing keys/values. Use UTF-8 and LF for consistent bytes across platforms.
5. Rerun against the pre-change baseline. Deliver the move, manifest, and references together. The checker is read-only; it never moves, rewrites, or reseals files.

The manifest format is `{ "version": 1, "files": { "architecture/YYYY-MM-DD-topic.md": "64-character lowercase SHA256" } }`. Keys are relative to archived and must correspond one-to-one with actual archived files, including each language. Create a manifest only on the first archive. Historical corrections follow section 5; no routine “ignore history differences” option is provided.

## 9. Unified checks and CI

The notes checks require **Node.js 22+** and use only built-ins. CI uses Node 24. The optional [F2 workspace](f2-workspace.md) builds three independent projects with locked npm dependencies on Node 24. Use `npm ci --ignore-scripts` in each project. Keep generated `node_modules` and `dist` out of source inventories. No backend runtime needs a Node server.

Run at the repository root:

```sh
npm run verify-notes
npm run test:notes
# Compare archive history with the actual pre-change commit, not the post-change HEAD.
npm run verify-notes -- --base <pre-change-commit-SHA>
```

Direct invocation is `node scripts/verify-notes.mjs`. `--root` selects another repository explicitly; `--base` must resolve to a commit there. Without a baseline, checks cover only the current tree/hashes and report that append-only history was not checked. Invalid refs, missing history, and damaged baseline manifests fail. A valid baseline genuinely lacking a manifest means the first archive.

| Automated scope | Not proved by this check |
| --- | --- |
| State, class, filename, header, required nonempty sections, bilingual note pairing and matching state | Whether a change is nontrivial, alternatives are real, or important decisions were fully recorded |
| Ordinary inline local Markdown links in active notes exist and stay inside the repository | External links, anchors, reference-style links, or complete Markdown syntax |
| Raw archive hashes, manifest correspondence, and preservation against an explicit Git baseline | Defense against someone authorized to change the checker/baseline; automatic recovery of lost data |
| Checker regression fixtures | Fons business behavior, platform support, performance, or tool compliance |

The [Notes workflow](../.github/workflows/verify-notes.yml) runs tests/checks on PRs and main pushes with full history and read-only repository permissions. PRs compare the event's base SHA; pushes compare its before SHA. Initial branch creation lacks a prior commit, so only the current tree is checked and the limitation is printed. Do not use pull_request_target to execute untrusted PR scripts with write permissions or secrets.

Notes moved from `.agents/notes` to `docs/notes`. A leftover legacy directory in the current tree fails to prevent silent omissions. Explicit Git baselines compare both old and new archive manifests; old Chinese filenames map to new `.zh-CN.md` filenames, preserving raw-byte hash checks. Conflicting/damaged manifests or archives without a manifest fail. No archives existed in the repository at this migration. Complete language links before future archival; frozen bytes are not subsequently changed.

After a history rewrite, the event baseline may not be an ancestor of the current branch. Before running repository scripts, the workflow fetches a missing event SHA separately. Its read-only token exists only for that fetch step, is not persisted in Git config, and is not passed to test steps. Fetch failure remains failure; falling back to current HEAD must not hide history differences.

A workflow file is not a required merge rule. Maintainers who need failed checks to block merging must configure its verify-notes job as required and separately manage administrator bypass. The PR template requests a note or reason for exemption; review judges sufficiency. This integration does not automatically change repository merge settings.

## 10. Bilingual documentation and layout

Only English README.md and AGENTS.md remain at the root; their Chinese counterparts are docs/README.zh-CN.md and docs/AGENTS.zh-CN.md. All other explanatory documents, contribution guides, PR templates, decision notes, and templates are under docs. English Markdown uses .md; Chinese uses .zh-CN.md. Each links to the other language.

Update both bodies for rule/design changes. Both languages impose the same constraints; reconcile translation discrepancies rather than letting implementations choose the more permissive version. Structural checking is not semantic review. JSON Schemas, SQL, fixed machine messages, and manifests remain shared; their fields, IDs, and protocol strings are not translated. Their explanatory documentation is bilingual.

## 11. Upstream source and installation boundaries

The method comes from [write-notes-like-deepseek](https://github.com/czm15053/write-notes-like-deepseek), inspected at [72573a5b179de7798bbb7c4aeacdc0df6bf62439](https://github.com/czm15053/write-notes-like-deepseek/tree/72573a5b179de7798bbb7c4aeacdc0df6bf62439). Fons references its decision-recording approach without copying the full skill, scripts, artwork, sample notes, or dashboard.

That version's README claims MIT, but its tree lacks the linked LICENSE file and package.json has no license field. Fons therefore records the source and independently authors adapted content; the README badge is not completed third-party license verification. Before importing upstream implementation, verify licensing, pin a version, and review differences and tool boundaries.

| Integration | Requirements | Current Fons choice |
| --- | --- | --- |
| Shared rules and contribution entry points | Read repository documents | Provided without tool or skill-installation dependence |
| Fons structure/archive check | Node.js 22+; history comparison also needs Git and a resolvable baseline | Independent development tool without third-party runtime dependencies |
| Original upstream skill | Upstream Node/npm, installer/network; tsx for checks; host command/CI setup | Not installed unchanged; no user-global configuration edits |
| CI merge gate | Successful workflow and configured required check | Workflow supplied; branch settings are not assumed |
| Decision dashboard | Additional upstream generators and HTML assets | No current requirement or rules dependency |

Explicit differences from upstream: assess CRUD and other changes by actual impact; no repeated confirmation for existing authorization; no invented alternative quota; distinguish design adoption from implementation; fail invalid archive baselines; retain necessary historical correction procedures; claim only checks actually performed.
