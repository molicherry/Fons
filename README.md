# Fons

English | [简体中文](docs/README.zh-CN.md)

Fons is a Go application and plugin framework. A database holds authoritative state. Applications can run headless or enable a React frontend.

**The default `go build ./cmd/fons` runs locally with SQLite and a CLI.** Optional features require explicit build tags. [Processor/v1](docs/processor-v1.md) and [Web SDK v1](docs/web-v1.md) have scoped compatibility baselines on Linux amd64 and Windows Server 2022 amd64. The [Go assembly preview](docs/go-preview.md) lets a separate application register trusted modules and opt into React. The [Go source baseline](docs/f4-freeze.md) is frozen for the reviewed preview. Public Go v1 awaits approval and ARM64 is deferred.

- The `fons_wasm` tag adds ordered Go/WASI processors, scoped grants and coordinated local backup and rollback.
- The separate `cmd/fons-workspace` accepts `fons_web` for independent React plugins and `fons_data` for PostgreSQL, named sources, events, durable tasks and optional Redis. Choose either tag or both.
- `cmd/fons-recovery` coordinates offline workspace recovery. `cmd/fons-service` runs the optional workspace under Windows SCM. Neither is part of the default build.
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
- Use the [F2 workspace guide](docs/f2-workspace.md) to run Web and data services, install two plugins and exercise recovery. The [F2 acceptance report](docs/f2-acceptance.md) includes Linux and Windows evidence.
- [Workspace recovery](docs/f3-recovery.md) covers coordinated backups, offline upgrades and rollback. [F3 acceptance](docs/f3-acceptance.md) explains native verification and budgets. See [amd64 results](docs/f3-preview.md) for the [independent Go application](docs/go-preview.md), E01–E08, read and write performance, Linux recovery and Windows coverage. See [earlier measurements](docs/f3-stability.md#integrated) and [the dependency inventory](docs/third-party.md).
- [F4 private amd64 delivery](docs/f4-release.md) pairs Linux and Windows packages with [native rebuilds and rollback](docs/f4-preview.md) and [SDK compatibility checks](docs/f4-compatibility.md).
- [F4 minimum systems](docs/f4-support.md) separates native clients, packaged programs and optional services. See [production release requirements](docs/f4-production.md) for the offline checks and outstanding approvals.
- Start a project with the [F4.1 developer kit and templates](docs/f4-tools.md). Use [F4.2 installation and rollback](docs/f4-install.md) and the [Releasebook pilot](docs/releasebook.md). See the [private RC checks and rebuild instructions](docs/f4-apps.md).
- [F4.3 storage and production checks](docs/f4-3.md) cover durable publishing, per-volume measurements, SDK upgrades and the seven open release conditions.
- [F0 prototype execution](docs/f0-prototypes.md): disposable experiments, case coverage, reproduction, and native-platform blockers.
- [Engineering and decision-note rules](docs/development.md): common rules, note states, and verification boundaries for all contributors.
- [Contributing](docs/CONTRIBUTING.md): entry points, submission requirements, and checks.

The [F1 record](docs/f1-acceptance.md) covers the default profile. The processor Host and the optional workspace use separate data layouts and recovery tools. Redis 8.0.2 process checks cover Linux. ARM64, physical power interruption and release qualification remain open. The disposable F0 experiments are under `prototypes/f0`. Formal Talus migration follows release.

Fons, `fons` and `@fons/web` are working names. The distribution license and formal support matrix remain undecided.

Project rules live in the engineering documentation; [AGENTS.md](AGENTS.md) and the contributing guide provide shared entry points. The project maintains no tool-specific configuration or skill wrappers. Node.js 22+ can run `npm run verify-notes` and `npm run test:notes` without npm dependencies. These checks are development tools, not backend runtime dependencies.
