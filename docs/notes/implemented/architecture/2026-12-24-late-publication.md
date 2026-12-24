# Agent Note: Take the record stream lock at the end of the owner transaction

Status: implemented

English | [简体中文](2026-12-24-late-publication.zh-CN.md)

## Problem

At 32 clients one PostgreSQL run had a 135.362 ms HTTP p99 including 116.94 ms in the publisher queue. A 57.51 ms permit hold in that phase overlapped a 52.75 ms sequence allocation and a 52.63 ms commit. No independent wake gap or CPU throttle overlapped that hold. Under the [ordered publication protocol](2026-12-24-event-write-path.md), each publisher previously held the stream row during result validation and receipt insertion.

## Decision

Under A10, A12 and AR07, change the opt-in workspace record command. Let the ordinary owner writer return its revision. On a new successful receipt insert, check the command, result contract, target and revision and publish the same opaque key and revision in that same transaction. Keep the event on the leased physical source. Continue to propagate any failure through the owner rollback, with no callback or retained transaction after commit. Keep both publisher slots, the subscription snapshot boundary, capacity checks, the synchronous commit and the default Host.

## Alternatives considered

Reserving blocks of sequence numbers can leave permanent holes after rollback. Sending before commit loses atomicity. Cross-command transactions and weaker synchronization change the recovery contract. A shorter critical section cannot remove physical flush delays.

## Verification

Each of the 8 paired [Linux runs](../../../f3-stability.md) checked 21,424 writes, receipts and deliveries. At 32 clients the mean interval after sequence allocation and before starting commit was 1.023 → 0.502 ms with PostgreSQL control and 1.013 → 0.471 ms with SQLite control. For these two profiles the worst HTTP p99 was 130.32 → 86.53 and 131.87 → 113.64 ms. Rate coefficients of variation were 6.54% → 4.89% and 9.18% → 8.36%. At 8 clients with PostgreSQL control the highest p99 rose from 83.36 to 168.39 ms. It included 160.15 ms waiting for a publisher. Three race runs checked capacity rollback, reused operation IDs, stale receipt replay, a conflicting request, incompatible results and consumption in both databases. Five more race runs cancelled or disconnected actual blocked PostgreSQL publishers. No partial writes survived. Retrying each operation produced one effect and a contiguous stream.

## Consequences

Publication now depends on the exact built-in command response. Reject mismatches and review this path if a provider, response or rejection changes. Aggregate device counters include other users. Do not treat correlations as attribution or accept partial publications.

## A10 / A12

Moving the receipt earlier means it can be staged while the publisher is waiting for the stream. In a separate test database lock the actual stream, wait for PostgreSQL to show both command sessions blocked on the increment, and check that readers still see only the earlier committed state. Cancel both requests and repeat with disconnection of just those session IDs in that database. Require no visible partial writes, both permits returned, reuse of the original operation IDs, a contiguous stream and one confirmed effect per successful operation. Never disconnect a keeper or unrelated backend.
