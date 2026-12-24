# Agent Note: 将服务备份绑定到实际 Windows 可执行文件

Status: proposed

[English](2026-12-24-service-recovery.md) | 简体中文

## Problem

[服务停机](../../implemented/architecture/2026-12-24-workspace-stop.zh-CN.md)与[联合恢复](../../implemented/architecture/2026-12-24-workspace-recovery.zh-CN.md)已分别通过验收。备份读取器只认识 `cmd/fons-workspace`。运行 `cmd/fons-service` 的运维人员无法固定实际源程序。用另行编译的前台 Host 替代会导致清单的两项发布摘要都不正确。

## Proposal

离线检查只新增准确的服务包路径，要求 Windows 构建元数据、`fons_service` 和所需的数据、Web 标签。保留前台程序校验、摘要和格式。遵循 AR09、AR11、AR12。保持服务身份、部署目录和生产 ACL 不变。密钥仅通过环境传给离线子进程。服务和离线工具仍相互独立。

## Alternatives considered

只支持前台部署会使服务停机后无法创建可核验的回退集。接受任何标签吻合的 Go 程序会混入其他应用。修改文件权限以管理员身份代替服务操作会破坏制品归属校验。

## Acceptance criteria

在 A11-03/04、A12-02 中停止真实 Web 服务，以同一账号运行实际恢复工具，拒绝错误 Host，发布到新的私有目录。在不同谱系下复读恢复后的外壳、记录、事件和任务总量。校验公开清单中的两项摘要与服务文件一致。保留原有回退、停机和权限检查。

## Risks

SCM 使用独立进程环境。测试控制器不得取得私有 Web 制品、快照或密钥。样例仅使用临时限定授权，由所有者清除私有状态。文件摘要固定指定的构建，运维人员仍须提供实际部署的副本。
