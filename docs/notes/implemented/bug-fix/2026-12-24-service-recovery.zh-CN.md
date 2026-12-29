# Agent Note: 将服务备份绑定到实际 Windows 可执行文件

Status: implemented

[English](2026-12-24-service-recovery.md) | 简体中文

## Problem

[服务停机](../architecture/2026-12-24-workspace-stop.zh-CN.md)与[联合恢复](../architecture/2026-12-24-workspace-recovery.zh-CN.md)已分别通过验收。备份读取器只认识 `cmd/fons-workspace`。运行 `cmd/fons-service` 的运维人员无法固定实际源程序。用另行编译的前台 Host 替代会导致清单的两项发布摘要都不正确。

## Decision

离线检查只新增准确的服务包路径，要求 Windows 构建元数据、`fons_service` 和所需的数据、Web 标签。保留前台程序校验、摘要和格式。遵循 AR09、AR11、AR12。保持服务身份、部署目录和生产 ACL 不变。密钥仅通过环境传给离线子进程。服务和离线工具仍相互独立。

## Alternatives considered

只支持前台部署会使服务停机后无法创建可核验的回退集。接受任何标签吻合的 Go 程序会混入其他应用。修改文件权限以管理员身份代替服务操作会破坏制品归属校验。

## Verification

[Windows Server 2022 第 51554740544 次运行](https://github.com/molicherry/Fons/actions/runs/51554740544)在 `b9aefc4` 上通过。[原生 SCM 测试](../../../../internal/workspace/service_windows_test.go)在两次停机时均保持一条未完成的 HTTP 请求。存在 SQLite 写锁竞争时停机耗时 151 毫秒，无竞争时耗时 29 毫秒。LocalService 准备并恢复受保护工作区，拒绝前台程序，核对新谱系下的固定外壳，复读修订 1 以及各一次的事件与任务效果。控制端无法读取受保护制品，服务已删除测试私有副本。[公开清单](../../../evidence/f3/amd64-20261224/windows/manifest-service.json)中的两项发布摘要均与实测服务程序一致。[原生报告](../../../evidence/f3/amd64-20261224/windows/f3.json)包括服务、程序构建配置对照、锁释放与两种数据库回退用例。

## Consequences

SCM 使用独立进程环境。测试控制器不得取得私有 Web 制品、快照或密钥。样例仅使用临时限定授权，由所有者清除私有状态。文件摘要固定指定的构建，运维人员仍须提供实际部署的副本。
