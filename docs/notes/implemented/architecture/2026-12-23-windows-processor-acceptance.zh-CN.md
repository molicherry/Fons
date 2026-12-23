# Agent Note: Windows amd64 制品发布与原生证据

Status: implemented

[English](2026-12-23-windows-processor-acceptance.md) | 简体中文

## Problem

初版处理器配置缺少 Windows 存储适配器。交叉编译无法核验私有文件、中断、句柄占用、实际 Wasm 执行与所有者 SID 校验。AR10～AR12、A07、A11 和 A12 要求分平台保留证据。

## Decision

仅在可选 Windows 构建内使用本机 NTFS。条目名称须精确匹配，私有目录限当前账号与 SYSTEM 访问，禁止重解析点与链接文件。先将同卷暂存内容刷盘，再禁止覆盖地发布。持久化步骤失败时拒绝登记。用 Windows Server 2022 amd64 原生运行 CLI、独立处理器、重启、恢复、反向验证与中断用例，保留源码、命令和日志摘要。

[158ee26 的首轮运行](https://github.com/molicherry/Fons/actions/runs/51363164516/attempts/1)在三插件负载下等候命名管道响应超时，[同源码复测](https://github.com/molicherry/Fons/actions/runs/51363164516/attempts/2)通过。首轮缺少分阶段计时，保留两次结果。增加连接、发送与响应计时，仍以三秒为总期限，不重试命令。将 Host 诊断输出写入临时文件，避免阻塞在无人读取的输出管道中。失败时保留已测部分，两平台各用三组新 Host 分别通过门槛。旧版本仍作单独对照。

## Alternatives considered

通用重命名不能保证各平台都禁止覆盖且已持久化。在 Linux 上运行 Windows 构建无法证明真实 SID、路径和文件行为。

## Verification

[运行 51354194343](https://github.com/molicherry/Fons/actions/runs/51354194343) 暴露了共享模式夹具错误。只读元数据的目录句柄允许重命名。改为申请读取权限后出现预期共享冲突，关闭句柄后可以发布。[运行 51355162212](https://github.com/molicherry/Fons/actions/runs/51355162212) 确立 Windows 旧版构建 `f6bcafa`。从独立检出的代码重新构建并核对其摘要后，用它验证第 2 版结构升级、旧 Host 回退和原回执重放。

[历史证据](../../../evidence/f2a/amd64-20261223/index.json)保留了三插件 p95 达到 262.64 ms、命名管道超时、默认与可选 Host 等待响应超标以及直接调用峰值达 328,752 KiB 的失败记录。[原生运行](https://github.com/molicherry/Fons/actions/runs/51373045734)在 Windows Server 2022 amd64 上通过默认构建的 289 个和带标签构建的 426 个测试及子用例，无跳过。另通过 19 个 Host 场景、14 个恢复用例和三轮独立延迟验收。覆盖其他本地账号与卷、锁竞争、实际授权和插件执行、精确文件名、重解析点、备用数据流、长路径与发布中断。详见[验收及边界](../../../f2a-acceptance.zh-CN.md)。

## Consequences

强制杀进程只验证进程中断，不能覆盖物理掉电或所有文件系统。无法确认所需刷盘的平台或设备应拒绝发布。更广的 ARM64 与发行门槛独立保留。
