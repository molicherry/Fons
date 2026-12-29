# Agent Note: Deliver independently installed React contributions on an optional Go host

Status: implemented

English | [简体中文](2026-12-23-web-extensions.zh-CN.md)

## Problem

F2a handles headless processors. A08 also requires independently distributed pages, explicit version negotiation and recovery from missed notifications, stale pages and revoked access.

## Decision

Use an opt-in composition with a loopback Go server, immutable integrity-checked assets, durable activation preconditions and separate browser and administrative credentials. Build shared ESM entries once. Lock external imports and typed SDK, compile two separate projects and compare their production graphs. Reauthorize subscriptions and scope every mount. A projection is authoritative only after a snapshot, invalidations are hints. Use a versioned acceptance budget before measurements.

An unmount can precede the subscription reply. Reserve an optional random client cancellation key scoped to the current session, while the Host still allocates the subscription ID and stream cursor. Cancel in-flight creation explicitly and expire abandoned initial connections. Invalidate the full set of mounts on a binding change so that unchanged plugins also restart their subscriptions. Keep pending operations in tab-scoped session storage and clear protected inputs on identity loss. Verify these races in a real browser.

A different cookie does not invalidate an open SSE connection. Switching a loopback browser to a different token retires the previous session under exclusive admission. Do not carry pending inputs to another identity. Check both browser and server cleanup. The SDK builder resolves sources from the invocation directory even when a tool imported esbuild before selecting a project.

The first Windows run counted ten Go download notices as packages on a cold cache. Preserve standard error separately from dependency and test output, compare the ordered package digests with the accepted F1 builds, and keep the numeric budgets. Resolve the Web and plugin schemas together offline. Reject application IDs outside the shared identifier grammar before creation.

A directory-count bound without collection would halt upgrades even after browser compatibility expires. Preserve every registered release until explicitly retired by digest and selection revision. The active or disabled selection, runtime and uncertain commits stay protected. Each release has a 24-hour minimum window from installation and its last deselection. Retire SQL references before a separate local sweep of aged unreferenced directories. Never traverse subdirectories or links. Keep static reads admitted until the checked buffer is detached from the file. Recheck before collection after a crash.

A lost request followed by a slot change can wedge a tab if the command never reached the Host. Reconcile at the original receipt route. A 404 alone keeps the pending command. Only an explicit retry from a strictly newer binding plus a matching missing receipt can retire the unusable request without resending it. Return a detached draft for review and never generate a replacement ID. Bound SSE connection setup and idle reads separately. Verify scope disposal order, errors and the two-second deadline in addition to real browser lifecycle tests.

A count alone could hide a duplicate case. Freeze the exact SDK and browser case lists, build pins, six ESM entries and both schemas. Measure from external HTTP send through both visible React projections with one warm-up and 24 measured updates per profile. Predeclare p95 2,000 ms and maximum 5,000 ms before running it. Keep this sample distinct from A12 endurance.

The F1 reporter recurses into the separately installed Web dependencies. Exclude only generated UI node_modules and dist directories from the default source inventory. Record the exact SQLite build, machine memory, specification digests, test entry points and selected read-only observations in the F2 report. Retain both successful and failed measurements and validate the report against the locked inputs. Logs and snapshots must exclude credentials.

Keep the original F0 Vite experiments as historical evidence. Use direct esbuild ESM splitting for the workspace so the builder can compare actual output specifiers with the metafile and lock one entry for each supported React subpath. Keep TypeScript checking separate and mandatory before every release build.

## Alternatives considered

Bundling React per extension breaks shared context. Running a Node service adds a runtime dependency. Polling without a cursor leaves a registration race.

## Verification

The [native runs](../../../f2-acceptance.md) at `9b9991a` passed the four SDK lifecycle cases and 35 scenarios per platform across three browser profiles. The exact six shared imports, independent build graphs, SDK sources, contribution schemas, releases and editor upgrade match the [Web v1 lock](../../../../tests/f2/web-v1.json). Both views updated within budget for all 144 measured external writes across the paired runs and 72 more on an independent Linux repeat. The default builds retain their prior binary and package digests.

## Consequences

Same-origin JavaScript requires trusted publishers. Loopback is a deployment boundary. Production TLS, hostile script isolation and full F3 qualification require separate evidence.
