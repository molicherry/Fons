# Agent Note: Windows amd64 制品发布与原生证据

Status: proposed

[English](2026-12-23-windows-processor-acceptance.md) | 简体中文

## Problem

处理器配置缺少 Windows 存储适配器。交叉编译无法核验私有文件、中断、句柄占用、实际 Wasm 执行与所有者 SID 校验。AR10～AR12、A07、A11 和 A12 要求分平台保留证据。

## Proposal

仅在可选 Windows 构建内使用本机 NTFS。条目名称须精确匹配，私有目录限当前账号与 SYSTEM 访问，禁止重解析点与链接文件。先将同卷暂存内容刷盘，再禁止覆盖地发布。持久化步骤失败时拒绝登记。用 Windows Server 2022 amd64 原生运行 CLI、独立处理器、重启、恢复、反向验证与中断用例，保留源码、命令和日志摘要。

[158ee26 的首轮运行](https://github.com/molicherry/Fons/actions/runs/51363164516/attempts/1)在三插件负载下等候命名管道响应超时，[同源码复测](https://github.com/molicherry/Fons/actions/runs/51363164516/attempts/2)通过。首轮缺少分阶段计时，保留两次结果。增加连接、发送与响应计时，仍以三秒为总期限，不重试命令。将 Host 诊断输出写入临时文件，避免阻塞在无人读取的输出管道中。失败时保留已测部分，两平台各用三组新 Host 分别通过门槛。旧版本仍作单独对照。

## Alternatives considered

通用重命名不能保证各平台都禁止覆盖且已持久化。在 Linux 上运行 Windows 构建无法证明真实 SID、路径和文件行为。

## Acceptance criteria

拒绝模拟、缺失用例和跳过。Windows 原生覆盖真实文件、锁、其他账号、大小写、长路径、占用、跨卷、非法制品、WAL、升级、命令回执和具名查询，另行回归默认构建。单独固定首个通过验收的 Windows 构建（`f6bcafa`）作为来源，验证第 2 版结构升级、原程序回退及升级前回执重放。Linux 执行相应用例时使用此前仅支持 Linux 的 `9b95525`。

## 首轮原生结果

[运行 51354194343](https://github.com/molicherry/Fons/actions/runs/51354194343) 中 F1 通过，目录占用用例失败。仅读元数据的句柄允许重命名，未触发预期的共享冲突。夹具改为申请实际读取权限，核对共享冲突或拒绝访问错误，关闭句柄后再重试。

## Risks

强制杀进程只验证进程中断，不能覆盖物理掉电或所有文件系统。无法确认所需刷盘的平台或设备应拒绝发布。更广的 ARM64 与发行门槛独立保留。
