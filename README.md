# Fons

English | [简体中文](docs/README.zh-CN.md)

Fons is a general application and plugin framework with a Go backend and a database as the source of authoritative state. It supports headless applications and plans an optional TypeScript + React frontend.

**The default build runs F1 locally with SQLite and a CLI.** The optional F2a build runs ordered Go/WASI processors with scoped read grants on Linux amd64 and Windows Server 2022 amd64. The [processor/v1 wire profile](docs/processor-v1.md) is frozen for these targets. The public SDK and multi-source features remain open. ARM64 is deferred.

- SQLite by default, with planned PostgreSQL primary storage and optional additional data sources.
- Trusted built-in Go modules and optional, bounded Wasm processors. React presentation plugins remain planned.
- Separate persistent configuration and observed runtime state, with explicit transaction, authorization, lifecycle, and recovery boundaries.
- An initial target of one Application and one Host on Linux/Windows, amd64 and arm64.

## Documentation

- [Project design](docs/design.md): scope, overall architecture, stages, and acceptance baseline.
- [Architecture constraints and shared contracts](docs/architecture-constraints.md): dependencies, ownership, identity, errors, retries, and cross-module invariants.
- [Detailed design delivery index](docs/detailed-design/README.md): core, plugins, Web, data sources, durable execution, handoff criteria, and open items.
- [Acceptance specification](docs/acceptance-spec.md): fixtures, fault triggers, expected results, and evidence for A01–A12.
- [Implementation plan](docs/implementation-plan.md): implementation batches, dependencies, and exit conditions.
- [F1 headless application](docs/f1-headless.md): build, initialize, invoke, recover and verify the current SQLite application.
- The [F2a processor guide](docs/f2a-processors.md) covers release pinning, ordering and grants. The [recovery guide](docs/f2a-recovery.md) explains coordinated backups, upgrades and rollback. See the [native acceptance results](docs/f2a-acceptance.md).
- [F0 prototype execution](docs/f0-prototypes.md): disposable experiments, case coverage, reproduction, and native-platform blockers.
- [Engineering and decision-note rules](docs/development.md): common rules, note states, and verification boundaries for all contributors.
- [Contributing](docs/CONTRIBUTING.md): entry points, submission requirements, and checks.

The design baseline establishes shared contracts and subsystem designs. Disposable F0 experiments remain under `prototypes/f0`; the separate root Go module implements the fixed F1 business flow. See the [F1 acceptance mapping](docs/f1-acceptance.md) for actual coverage and remaining boundaries. Independent UI, multiple sources, SDK publication and release qualification remain later work. A detailed-design draft does not imply frozen contracts or passed acceptance. Talus contributes representative scenarios early; formal migration follows the framework release.

Fons, `fons`, and `@fons/web` are working names. Distribution licensing, exact dependency versions, and the formal support matrix will be decided in their respective stages.

Project rules live in the engineering documentation; [AGENTS.md](AGENTS.md) and the contributing guide provide shared entry points. The project maintains no tool-specific configuration or skill wrappers. Node.js 22+ can run `npm run verify-notes` and `npm run test:notes` without npm dependencies. These checks are development tools, not backend runtime dependencies.
