# Agent Note: Consolidate Bilingual Documentation

Status: implemented

English | [简体中文](2026-10-31-bilingual-documentation.zh-CN.md)

## Problem

Documentation was spread across the root, hidden directories, and docs, with Chinese-only bodies. The user requires English README.md and AGENTS.md at the root, all other documentation under docs, and both English and Chinese versions.

## Decision

English Markdown uses `.md`; Simplified Chinese uses `.zh-CN.md`, with reciprocal language links. The two root entry points link to Chinese counterparts in docs. Contribution guides, PR templates, decision records, templates, and the complete design documents now live under docs in both languages. JSON Schemas, SQL, and fixed machine examples remain shared, with bilingual explanations.

Decision records moved to docs/notes. The checker requires a language pair with matching Status, validates references and archive integrity, and rejects leftover legacy notes. Explicit Git baselines still inspect both old and new archive manifests. Legacy Chinese archive filenames map to .zh-CN.md while preserving their raw-byte hashes; path changes cannot silently bypass archive protection. The LF checkout rule was updated to the new note path.

The engineering rules require both language versions to be maintained in the same change. Their requirements, identifiers, examples, states, and evidence must agree. Translation does not change design or implementation status.

## Alternatives considered

Translating only README would reduce work but would not meet the requirement for all documentation. Mixing both languages in one file would make the long detailed designs harder to read; separate bodies with language links were chosen. Duplicating Schema/SQL files would create contract drift, so those machine artifacts remain shared.

## Consequences

All explanatory Markdown now has English and Chinese versions, with two explicit root entry points and a common documentation directory. Maintaining both languages costs additional review effort. Pairing and link checks detect structural omissions but cannot prove semantic translation accuracy; contract changes still need review.

This implemented status covers documentation layout, translations, and development checks. It does not report framework implementation or runtime acceptance.

## Verification

On 2026-10-31, checked 22 Markdown language pairs, reciprocal language links, 321 local references, matching design heading/table structure, and the same 57 acceptance cases. Cross-review corrected two ambiguous plugin translations. Shared JSON/SQL artifacts remain byte-identical to the previous design commit.

`npm run test:notes` passes 22 tests, including missing language partners, mismatched state, legacy-directory rejection, and archive migration/tampering/deletion/conflict checks. `npm run verify-notes -- --base ff7b8db1dac9f7f8a9e5bef3512ec8e4c6566427` and `git diff --check` pass. The root Markdown set is exactly README.md and AGENTS.md. No framework functional or platform acceptance was executed.
