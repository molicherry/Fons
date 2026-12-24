# Agent Note: Group waiting PostgreSQL ownership checks

Status: implemented

English | [简体中文](2026-12-24-ownership-probe.zh-CN.md)

## Problem

The dedicated primary session serializes checks. In a native diagnostic, 2,016 HTTP writes with workers active included 16,970 ownership probes. All callers combined spent 23.16 s in Verify, of which 5.08 s were spent checking the lock on the server.

## Decision

In `fons_data`, read a per-store counter before waiting for the keeper. Increment it inside the permit immediately before each new probe. A waiter holding the permit can share a successful check only if the probe started after that waiter sampled the counter. Loss remains terminal. Keep the independent timeout, monitor, per-transaction identity checks, row locks, handover and synchronous commit.

## Alternatives considered

A positive time-to-live or joining a probe that is already running can miss an explicit unlock before entry. New keeper connections cannot prove ownership of the original session.

## Verification

[Real PostgreSQL tests](../../../../internal/storage/postgres/probe_test.go) held 32 callers behind the same permit and counted one fresh probe. Cancellation, an explicit unlock and loss during a probe produced the expected errors under the race detector. During two 2,016-write HTTP phases with a PostgreSQL primary, 15,237 and 15,328 calls needed 11,669 and 11,808 keeper queries. The two earlier-build phases used 17,284 and 16,617 calls and queries respectively. Background worker counts vary. Other write changes were active, so the counts demonstrate sharing without isolating its effect on request time. The additional PostgreSQL source with a SQLite primary has no keeper.

## Consequences

A shorter queue can expose contention elsewhere. Every waiter still passes through the exclusive permit.
