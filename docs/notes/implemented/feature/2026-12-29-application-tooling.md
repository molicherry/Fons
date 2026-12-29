# Agent Note: Develop independent applications from a pinned offline kit

Status: implemented

English | [简体中文](2026-12-29-application-tooling.zh-CN.md)

## Problem

The [frozen Go preview](../../../f4-freeze.md) can be consumed outside Fons, but a developer still has to prepare a proxy, select the right version and assemble examples by hand.

## Decision

Implement the [scaffolding design](../../../design.md#section-12) as a separate Go module and developer executable. Generate minimal, headless, Web and processor projects. Keep builds offline with a pinned complete SDK and an isolated module cache. Compile, test, run, diagnose and package real clients. Reuse the processor ABI and React pins. No new dependency in the default Host.

## Alternatives considered

Adding commands to the default runtime would pull development tooling into every installation. A local replacement would hide checksum and import mistakes in E01.

## Verification

The [native reports](../../../f4-apps.md) passed at `ec4fbef` on Debian 13, Ubuntu 24.04 and Windows Server 2022 amd64. Each run generated four independent projects, reproduced archives, rejected ten invalid creation requests and exercised the checked Go, React and processor profiles. A real F2a Host invoked the generated guest. A browser verified both the supplied and modified editor. Each default executable matched its earlier platform digest. The developer tools and locked file proxy are separate from the deployment runtime. See the [developer guide](../../../f4-tools.md).

## Consequences

The private SDK and prebuilt Web assets have exact compatibility limits. The kit needs the pinned Go compiler. Distribution rights and ARM64 remain open.
