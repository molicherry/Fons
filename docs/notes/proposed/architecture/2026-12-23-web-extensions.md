# Agent Note: Deliver independently installed React contributions on an optional Go host

Status: proposed

English | [简体中文](2026-12-23-web-extensions.zh-CN.md)

## Problem

F2a handles headless processors. A08 also requires independently distributed pages, explicit version negotiation and recovery from missed notifications, stale pages and revoked access.

## Proposal

Use an opt-in composition with a loopback Go server, immutable integrity-checked assets, durable activation preconditions and separate browser and administrative credentials. Build shared ESM entries once. Lock external imports and typed SDK, compile two separate projects and compare their production graphs. Reauthorize subscriptions and scope every mount. A projection is authoritative only after a snapshot, invalidations are hints. Use a versioned acceptance budget before measurements.

## Alternatives considered

Bundling React per extension breaks shared context. Running a Node service adds a runtime dependency. Polling without a cursor leaves a registration race.

## Acceptance criteria

Run A08-01 through A08-04 in Chromium and at HTTP, artifact and transaction boundaries. Demonstrate install, replacement, rejection, recovery, idempotency, unload cleanup and a headless build with no Web dependencies. Publish a compatibility baseline only after the two projects pass.

## Risks

Same-origin JavaScript requires trusted publishers. Loopback is a deployment boundary. Production TLS, hostile script isolation and full F3 qualification require separate evidence.
