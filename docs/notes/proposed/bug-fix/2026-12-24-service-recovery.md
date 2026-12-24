# Agent Note: Bind a service backup to the actual Windows executable

Status: proposed

English | [简体中文](2026-12-24-service-recovery.zh-CN.md)

## Problem

[Service stop](../../implemented/architecture/2026-12-24-workspace-stop.md) and [coordinated recovery](../../implemented/architecture/2026-12-24-workspace-recovery.md) pass separately. The backup reader recognizes only `cmd/fons-workspace`. Operators running `cmd/fons-service` cannot pin the actual source executable. Substituting a separately built foreground Host would put the wrong identity in both release entries.

## Proposal

Extend the offline profile check to the exact service package with Windows build metadata, `fons_service` and the selected data and Web tags. Preserve the existing foreground check, host pin and format. Apply AR09, AR11 and AR12. Keep the service identity, the deployment directory and every production ACL unchanged. Supply secrets only to the offline child process. Keep the original service and offline tool separate.

## Alternatives considered

Restricting support to foreground deployments leaves the stopped service without a verifiable rollback set. Accepting any Go binary with the right tags allows unrelated applications. Changing file permissions to let an administrator impersonate the service breaks artifact ownership checks.

## Acceptance criteria

In A11-03/04 and A12-02 stop the live Web service, invoke the real recovery CLI under the matching account, reject the wrong Host, publish to a new private root, and read the restored shell, records, event and task totals under a different lineage. Check both public manifest digests against the service binary. Keep all earlier rollback, shutdown and access checks.

## Risks

SCM uses a separate process environment. The test controller must not gain access to private Web assets, snapshots or keys. Use scoped temporary access for the fixture and remove its private state from the owning account. A file digest identifies the nominated build and still depends on the operator supplying the deployed copy.
