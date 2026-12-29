# Agent Note: Keep Web SQLite statements with the writing connection

Status: implemented

English | [简体中文](2026-12-25-web-sqlite-writer.zh-CN.md)

## Problem

At 32 clients, Web-only command requests often spent most of their time waiting for earlier writes. The [timing study](../testing/2026-12-24-tail-attribution.md) found groups of long waits during file synchronization and while executing transactions. A 48-process comparison suggested that reusing SQL during the serialized part could help. Two failure cases also needed fixes. A failed SQLite open could leave a typed nil in the Host's database interface. A first attempt to keep statements beyond a connection loan could crash after a pool eviction.

## Decision

Attach the SQLite database only after a successful open in every workspace. An open error reaches the caller and cleanup can release the local lock. Keep initialization on the existing path. For an existing `fons_web` SQLite workspace without `fons_data`, use the pinned driver's connector, the existing preflight and ownership bootstrap, WAL, FULL, a 3 s busy timeout and foreign keys. Keep the original transaction code, including the live epoch check, the read-only guard, rollback and unknown-commit handling.

Keep the total limit at four connections. Give reads three preferred slots. When those are occupied a reader can borrow the fourth by acquiring the same token a writer needs. A waiting reader can take the first available slot in either pool, observe cancellation or leave on shutdown. This keeps most changes to SQLite's `query_only` flag off the writing connection. An overflow read still uses the same guard. Closing the pools wakes readers outside the pools and allows existing loans to finish.

Only the writer's physical connection can retain statements. Allow up to eight distinct parameterized `SELECT`, `INSERT` or `UPDATE` statements of up to 1,024 bytes within marked record command callbacks. Preparation never changes which SQL the transaction allows. Rebind every argument and repeat the authorization, digest, planning, revision, window and receipt checks. An occupied cursor, an extra statement or an unmarked operation uses the ordinary driver path. Clear statements on rollback and close them before the SQLite handle on eviction or shutdown. No hooks are registered globally.

## Alternatives considered

A dedicated `*sql.Conn` alone gained 0.76% in the median paired 32-client trial. Inserting the receipt before a conflict lookup lost 6.02% with eight clients. A private prototype that prepared a fixed list of six SQL strings was fast, but forced storage to know the example's schema. The general implementation recognizes eligible commands without copying business SQL into storage.

The first general version retained a loan and its `*sql.Stmt` handles. It completed 297,216 requests. Forcing `driver.ErrBadConn` then demonstrated that the pool could close SQLite before the statements, causing a panic on cleanup. Put statement ownership on the physical connection instead. The driver connector also allows the pool to replace a failed connection without replaying a command.

A single shared pool kept all four loans available. In 36 pairs it improved 32-client write throughput 28 times, but the pooled p99 went from 66.37 to 66.67 ms. Switching `query_only` on and off forced 128 automatic recompiles over 128 inserts. Plain read transactions without switching caused zero in the isolated control. The read guard is necessary. Prefer different connections instead of changing that guard. When the first split implementation was fully occupied, shutdown left an extra reader waiting until timeout. Add an explicit shutdown signal for that wait.

## Verification

The pure Web gate runs 23 tests including subtests. Ten Linux race runs passed. Exercise rollback, constraints, a cancelled cursor, query failure, retirement of the underlying connection and an SQLite page limit. After a real `SQLITE_FULL` the old row survives, the failed insert is absent and the same request succeeds with capacity restored. Four active readers keep stable snapshots while the extra caller exits on shutdown. Sharing an operation ID across 16 callers, losing permission, changing a digest and sending a stale revision exercise real workspace authorization and replay.

Two Web-only child processes exit without cleanup at the trusted before-commit and after-commit checkpoints. The first restart finds revision 1 with no second receipt, the second finds revision 2 with its receipt. Both obtain a fresh epoch, retry the same ID twice and end with exactly revision 2. Cancelled initialization permits a clean retry. Two CLI restarts at the maximum ownership term changed from a panic to one redacted error each, with unchanged ownership and configuration.

In the [Linux `6d5ddb2` comparison](../../../f3-web-writes.md#web-client) the 36 pairs improved sustained throughput by a median 18.31%. Pooled p99 fell from 61.35 to 53.01 ms. The batch rate CV rose from 12.43% to 13.26%. The default and processor executables remained byte-identical. Keep 4 connections and the existing 8-statement bound. The [extra reader and ownership preparation](../../../f3-web-writes.md#web-reader) reduced CPU time without meeting the burst and variability criteria. Windows native checks remain pending.

## Consequences

The example needs no new dependencies, schema, operational setting or service. The Web-only process uses two SQL pools with at most four open connections in total. The second pool adds one standard Go connection-opener goroutine. At most eight statements remain prepared. An overflow reader may still cause recompilation. Synchronization waits and scheduling can still affect a whole group. Keep the original durability and resource limits and retain contrary observations. The default and processor builds do not include the connector. Data-enabled workspaces keep their existing runtime path.
