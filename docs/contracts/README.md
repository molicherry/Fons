# Fons Detailed Design Contract Attachments

English | [简体中文](README.zh-CN.md)

Version 0.2, updated 2026-12-23. These shared contracts constrain the corresponding implementations. The F2 checks resolve the Web references offline and verify the enabled SQL groups against deployed migrations in both dialects.

These files express some detailed-design field constraints as parseable Schemas, SQL, and fixed examples. Implementations must preserve their semantics. Design SQL is not an installation script that already handles migration versions, ownership acquisition, or failure recovery. See the [detailed design delivery index](../detailed-design/README.md) for status and outstanding runtime validation.

| Attachment | Owning design | Validation boundary |
| --- | --- | --- |
| [SQLite control-table DDL](core-control.sqlite.sql) | [Core](../detailed-design/core.md) | Fields, keys, constraints, indexes; does not execute takeover, migration, or business-commit protocols |
| [Core fixed examples](core-examples.json) | Core management protocol, digests, idempotency | Inputs, canonical output, expected values; not runtime reports |
| [Plugin manifest Schema](plugin-manifest.schema.json) | [Processing plugins](../detailed-design/plugins.md) | Fields/structure; authorization, file contents, origin trust, and cross-field semantics need separate checks |
| [processor/v1 Schema](processor-v1.schema.json) | Wasm requests/responses | Envelopes/fields; does not prove guest/import toolchains or cancellation feasibility |
| [Web contribution Schema](web-contribution.schema.json) | [Web](../detailed-design/web.md) | UI contributions and related manifest fields; does not prove React runtime sharing |
| [Durable-execution SQLite DDL](data-execution.sqlite.sql), [PG DDL](data-execution.postgres.sql) | [Data sources and durable execution](../detailed-design/data-execution.md) | Registration, ownership, event/task durable models; provides no cross-source atomicity |
| [Backup manifest Schema](backup-v1.schema.json) | Coordinated backup and recovery | Manifest structure; digests, key recoverability, and data consistency require independent verification |
| [Contract examples](examples/) | Positive/negative examples for each Schema | valid/invalid states design expectations; some semantic rejection cannot be expressed by Schema alone |

JSON Schema uses Draft 2020-12. The selected implementation validator must declare its dialect/keyword support, lock its dependency version, and pass repository examples plus acceptance boundary variants. Production validation must not freely fetch external `$ref` URLs. Register project Schemas locally at fixed versions. `$id` identifies a Schema; it does not imply a deployed service.

JSON parsers must reject duplicate keys before constructing an object; Schema cannot recover keys a parser already overwrote. UTF-8 byte limits, request digests, path normalization, release digests, matching/conflicting idempotent redelivery, revisions, and authorization follow the prose contracts. Passing Schema does not authorize commit or activation.

If field tables, Schemas, DDL, and examples conflict, block the affected handoff and correct them together. Do not maintain contradictory “documentation” and “implementation” contracts. Creating design SQL in an in-memory database proves syntax and some constraints only, not the selected driver's WAL, locks, epoch barriers, or file behavior on four platforms.
