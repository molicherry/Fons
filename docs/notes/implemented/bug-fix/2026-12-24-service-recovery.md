# Agent Note: Bind a service backup to the actual Windows executable

Status: implemented

English | [简体中文](2026-12-24-service-recovery.zh-CN.md)

## Problem

[Service stop](../architecture/2026-12-24-workspace-stop.md) and [coordinated recovery](../architecture/2026-12-24-workspace-recovery.md) pass separately. The backup reader recognizes only `cmd/fons-workspace`. Operators running `cmd/fons-service` cannot pin the actual source executable. Substituting a separately built foreground Host would put the wrong identity in both release entries.

## Decision

Extend the offline profile check to the exact service package with Windows build metadata, `fons_service` and the selected data and Web tags. Preserve the existing foreground check, host pin and format. Apply AR09, AR11 and AR12. Keep the service identity, the deployment directory and every production ACL unchanged. Supply secrets only to the offline child process. Keep the original service and offline tool separate.

## Alternatives considered

Restricting support to foreground deployments leaves the stopped service without a verifiable rollback set. Accepting any Go binary with the right tags allows unrelated applications. Changing file permissions to let an administrator impersonate the service breaks artifact ownership checks.

## Verification

[Windows Server 2022 job 51554740544](https://github.com/molicherry/Fons/actions/runs/51554740544) passed on `b9aefc4`. The [native SCM test](../../../../internal/workspace/service_windows_test.go) kept an HTTP request incomplete in both stops. Stopping took 151 ms with SQLite write contention and 29 ms without it. LocalService prepared and restored the protected workspace. It rejected the foreground executable, checked the pinned shell under a new lineage and read revision 1 with one event effect and one task effect. The controller could not read protected artifacts. The service removed the private test copies. Both release digests in the [public manifest](../../../evidence/f3/amd64-20261224/windows/manifest-service.json) match the measured service binary. The [native report](../../../evidence/f3/amd64-20261224/windows/f3.json) includes the service, executable profile controls, lock release and both database rollback cases.

## Consequences

SCM uses a separate process environment. The test controller must not gain access to private Web assets, snapshots or keys. Use scoped temporary access for the fixture and remove its private state from the owning account. A file digest identifies the nominated build and still depends on the operator supplying the deployed copy.
