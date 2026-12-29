# Contributing to Fons

English | [简体中文](CONTRIBUTING.zh-CN.md)

Start with the [shared development entry point](../AGENTS.md), [engineering and decision-note rules](development.md), and the designs relevant to your task. The same rules apply to human developers and every coding harness.

Fons has a [private amd64 candidate](f4-apps.md). Use the [detailed design delivery index](detailed-design/README.md) to check contracts and open items for your scope; development batches are in the [implementation plan](implementation-plan.md). The design owner supplies architecture, detailed contracts, and acceptance criteria. The implementation team supplies prototypes and runtime evidence. Prove key assumptions with reproducible examples before expanding capabilities.

When submitting changes:

- Maintain nontrivial decisions with their related implementation and verification in the same delivery. Mechanical changes do not need an artificial note.
- Report checks actually performed, their outcomes, and limitations. Contract changes update affected AR constraints, subsystem designs, Schemas/examples, and A-numbered acceptance cases; explain compatibility, migration, and open-item impacts. Private implementation adjustments do not need a duplicate architecture document.
- Run `npm run verify-notes` using Node.js 22+. Checker changes also require `npm run test:notes`. No npm dependencies are needed; Node is only used for development checks.
- For archive changes, run `npm run verify-notes -- --base <pre-change-commit>` to compare history. Fix an unresolvable baseline; do not treat it as an initial archive.
- Link the decision note in the PR description, or explain why none is needed. CI cannot determine whether tradeoffs are genuine or business behavior is correct.
- Update both language versions when changing documentation. A translation must preserve requirements, contract identifiers, examples, state, and remaining limitations.

## Integration checks

Open contributions against `main`. [Mainline amd64 acceptance](../.github/workflows/mainline-amd64.yml) checks the temporary merge commit for each PR and the actual commit after a push. Keep full history and use a merge commit when integrating the acceptance branch. The native checks need exact historical ancestors and the original three F4 workflow files. Keep their evidence separate from a new run.

The [Windows processor](../.github/workflows/f2a-processors.yml) and [workspace](../.github/workflows/f2-workspace.yml) workflows run independently on both events. Keep both run IDs for the F3 review. The mainline workflow calls the Linux build comparison and offline evidence verification. Its two native jobs check Go clients and rebuild the application kits. Windows also exercises the earlier private delivery. Notes, F1 and the F0 Linux checks run in separate workflows on every PR and push to `main`. The [extended Linux tests](f3-acceptance.md) use a dedicated machine and the actual integrated commit. A successful CI run does not authorize publication or configure branch protection.

Publishing, pushing, rewriting history, production changes, and data deletion still follow task authorization and repository management rules. The note process itself grants none of those permissions.
