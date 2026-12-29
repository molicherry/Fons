# Agent Note: Develop independent applications from a pinned offline kit

Status: proposed

English | [简体中文](2026-12-29-application-tooling.zh-CN.md)

## Problem

The [frozen Go preview](../../../f4-freeze.md) can be consumed outside Fons, but a developer still has to prepare a proxy, select the right version and assemble examples by hand.

## Proposal

Implement the [scaffolding design](../../../design.md#section-12) as a separate Go module and developer executable. Generate minimal, headless, Web and processor projects. Keep builds offline with a pinned complete SDK and an isolated module cache. Compile, test, run, diagnose and package real clients. Reuse the processor ABI and React pins. No new dependency in the default Host.

## Alternatives considered

Adding commands to the default runtime would pull development tooling into every installation. A local replacement would hide checksum and import mistakes in E01.

## Acceptance criteria

Build from a directory outside Git on Linux and Windows amd64. Check all four templates, rejected names and overwrites, module identity, authentication, Web use, actual processor admission, offline builds and default size. Reuse existing A and E checks for unchanged inputs.

## Risks

The private SDK and prebuilt Web assets have exact compatibility limits. The kit needs the pinned Go compiler. Distribution rights and ARM64 remain open.
