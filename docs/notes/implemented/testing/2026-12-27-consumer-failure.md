# Agent Note: Keep failure context from independent load tests

Status: implemented

English | [简体中文](2026-12-27-consumer-failure.zh-CN.md)

## Problem

The first E02 repeat at `6ae102d` stopped after 135 successful processes. Pair `32` exited with status 1 at the start of order 27. The [runner](../../../../tests/f3/repeat_notebook.py) captured the child output, but only the exception reached the log. That attempt cannot distinguish an unsuccessful request from a budget violation. Its incomplete report has SHA-256 `f046a4b6f8cc9315606221f30158588cf1d8cd870e44c36b733a1b2dd2a31539`. Retain the result separately.

## Decision

Keep the ordinary consumer and [timed copy](../../../../tests/f3/notebook_phases.py) on the same execution path. Before propagating a nonzero exit or timeout, attach the position, timestamps, exit status, timeout flag and output digest to the incomplete report. Include the first recognized load stage, mode and round when available. Only emit bounded fixture values. Refuse a success report carrying failure information. Do not alter the application, fixture, timeouts, aggregation or execution order.

## Alternatives considered

Raw console output may contain identifiers, local paths or application data. Restarting at a missing position would splice two measurement periods. Preserve each failure and start a separate full comparison. Retain no child output in the public evidence.

## Verification

Test the nonzero exit and timeout paths without a database. Confirm that the original exception propagates, unknown output stays private and failure markers prevent a successful review. Run the full release checks on a clean revision.

The [focused tests](../../../../tests/f3/test_repeat_notebook.py) exercised budget and apply failures, a timeout without output, malformed private output and attempted review with a failure marker. A separate disposable process wrote a synthetic budget failure to stderr and exited with code 1. Its reported stage, mode, round and output digest matched. These tests do not identify the cause of the lost message.

Before changing the runner, a fresh series at `6ae102d` started from calibration, repeated all 155 processes with unchanged budgets and passed. The original 135 records were not reused. A separate 26-process timing study passed on that revision. Retain all three observations outside the replacement qualification run.

## Consequences

The stage identifies where a check failed. It cannot explain a scheduler delay or distinguish two checks combined in an older test message. Never infer a cause for the missing output of the first attempt.

At [`fea5bee`](../../../f3-preview.md#consumer-load) the 155 ordinary and 26 diagnostic processes all passed. The [earlier incomplete run](../../../f3-comparisons.md) remains separate. The independent replay of application 4 with both SDK versions still checks startup refusal for the older SDK.
