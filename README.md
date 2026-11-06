# Fons

English | [简体中文](docs/README.zh-CN.md)

Fons is a general application and plugin framework with a Go backend and a database as the source of authoritative state. It offers an optional TypeScript + React frontend and also supports headless applications.

**Current status: design stage.** The repository does not yet contain a runnable framework, SDK, or release artifact. The capabilities below are design targets; support claims require implementation and acceptance evidence.

- SQLite by default, with planned PostgreSQL primary storage and optional additional data sources.
- Trusted built-in Go modules, bounded Wasm processing plugins, and trusted React presentation plugins.
- Separate persistent configuration and observed runtime state, with explicit transaction, authorization, lifecycle, and recovery boundaries.
- An initial target of one Application and one Host on Linux/Windows, amd64 and arm64.

## Documentation

- [Project design](docs/design.md): scope, overall architecture, stages, and acceptance baseline.
- [Architecture constraints and shared contracts](docs/architecture-constraints.md): dependencies, ownership, identity, errors, retries, and cross-module invariants.
- [Detailed design delivery index](docs/detailed-design/README.md): core, plugins, Web, data sources, durable execution, handoff criteria, and open items.
- [Acceptance specification](docs/acceptance-spec.md): fixtures, fault triggers, expected results, and evidence for A01–A12.
- [Implementation plan](docs/implementation-plan.md): implementation batches, dependencies, and exit conditions.
- [F0 prototype execution](docs/f0-prototypes.md): disposable experiments, case coverage, reproduction, and native-platform blockers.
- [Engineering and decision-note rules](docs/development.md): common rules, note states, and verification boundaries for all contributors.
- [Contributing](docs/CONTRIBUTING.md): entry points, submission requirements, and checks.

The design baseline establishes shared contracts and subsystem designs. Disposable F0 experiments now have executable entries and scoped evidence under `prototypes/f0`; these are not a runnable framework, a frozen SDK, or four-platform qualification. Subsequent implementation develops the minimal business flow, independent UI, multiple data sources, and release capabilities. A detailed-design draft does not imply frozen contracts or passed acceptance. Talus contributes representative scenarios early; formal migration follows the framework release.

Fons, `fons`, and `@fons/web` are working names. Distribution licensing, exact dependency versions, and the formal support matrix will be decided in their respective stages.

Project rules live in the engineering documentation; [AGENTS.md](AGENTS.md) and the contributing guide provide shared entry points. The project maintains no tool-specific configuration or skill wrappers. Node.js 22+ can run `npm run verify-notes` and `npm run test:notes` without npm dependencies. These checks are development tools, not backend runtime dependencies.
