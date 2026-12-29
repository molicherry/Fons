# Agent Note: Bound workspace shutdown across operating systems

Status: implemented

English | [简体中文](2026-12-24-workspace-stop.zh-CN.md)

## Problem

The optional workspace cancels workers on stop, but currently starts HTTP shutdown after local control draining. A timeout may leave active handlers while deferred cleanup releases the lock. Windows service stops do not use the shared shutdown path yet. See [Host lifetime](../../../design.md) and [A12-02](../../../acceptance-spec.md).

## Decision

Apply AR01, AR06 and AR12. Close admission and dispatch first. Drain the transport paths and workers concurrently against one five-second deadline. Verify primary ownership, close borrowed pools and the primary, and release local exclusion last. On overrun, refuse to report clean completion. Retain the lock until outstanding writers actually exit or the OS ends the process. Record a bounded, sanitized local diagnostic for uncertain outcomes and expose its presence on restart. A local file cannot establish a final committed database state.

Offer a separate Windows-only service entry point using the locked Go service adapter. Let SCM stop and shutdown run the same Host path as a foreground signal. Keep service installation explicit and out of all default builds. Exercise a uniquely named temporary service under a low-privilege account on an isolated Windows runner and remove it after the test.

## Alternatives considered

Closing the lock when the timer expires permits overlapping writers. Sending only a console interrupt would leave SCM control untested. Installing a long-lived service on developer machines would change the deployment without an explicit operator choice.

## Verification

The [Linux process case](../../../../tests/f3/signal_linux_test.go) received SIGTERM with two database sessions waiting for locks and partial HTTP and local frames. In one native trial it stopped in 15 ms. The restart retained revision 1, replay reached revision 2 exactly once, and the task kept one effect. Both primary engines retained exclusion after a 50 ms injected timeout. Losing the PostgreSQL keeper produced a redacted notice. Clearing the read deadline after cancellation could previously prolong the drain. A deterministic net.Pipe regression now checks that reads stay interrupted and writes can still acknowledge stop. [Windows Server 2022 run 51488017783](https://github.com/molicherry/Fons/actions/runs/51488017783) used the actual service identity for setup and verification. SCM stopped the busy and restarted Web service in 150 and 25 ms. A different identity was denied access. The lock and port were free after each stop, with one event effect and one task effect.

## Consequences

A blocked database driver can outlive a cancellation deadline. Prefer explicit failure and continued fencing. Local diagnostics may themselves fail to persist if the filesystem is unavailable. Tests must use disposable service names, storage and access grants. A process stop cannot qualify physical power loss.
