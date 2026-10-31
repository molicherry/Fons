# Contributing to Fons

English | [简体中文](CONTRIBUTING.zh-CN.md)

Start with the [shared development entry point](../AGENTS.md), [engineering and decision-note rules](development.md), and the designs relevant to your task. The same rules apply to human developers and every coding harness.

The framework is in the design stage. Use the [detailed design delivery index](detailed-design/README.md) to check contracts and open items for your scope; development batches are in the [implementation plan](implementation-plan.md). The design owner supplies architecture, detailed contracts, and acceptance criteria. The implementation team supplies prototypes and runtime evidence. Prove key assumptions with reproducible examples before expanding capabilities.

When submitting changes:

- Maintain nontrivial decisions with their related implementation and verification in the same delivery. Mechanical changes do not need an artificial note.
- Report checks actually performed, their outcomes, and limitations. Contract changes update affected AR constraints, subsystem designs, Schemas/examples, and A-numbered acceptance cases; explain compatibility, migration, and open-item impacts. Private implementation adjustments do not need a duplicate architecture document.
- Run `npm run verify-notes` using Node.js 22+. Checker changes also require `npm run test:notes`. No npm dependencies are needed; Node is only used for development checks.
- For archive changes, run `npm run verify-notes -- --base <pre-change-commit>` to compare history. Fix an unresolvable baseline; do not treat it as an initial archive.
- Link the decision note in the PR description, or explain why none is needed. CI cannot determine whether tradeoffs are genuine or business behavior is correct.
- Update both language versions when changing documentation. A translation must preserve requirements, contract identifiers, examples, state, and remaining limitations.

Publishing, pushing, rewriting history, production changes, and data deletion still follow task authorization and repository management rules. The note process itself grants none of those permissions.
