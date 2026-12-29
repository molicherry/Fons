# F4.2 • 安装和恢复单个应用

[English](f4-install.md) | 简体中文

在可信本机使用 [amd64 私有包](f4-quick.zh-CN.md)中的独立 `fons-install`，Windows 程序带 `.exe` 后缀。无需编译器、Node、包仓库、后台服务或提权。将安装器保存在实例根目录之外。默认框架 CLI 保持不变。

## 授权和存储

执行前从独立可信渠道取得工具包和应用 ZIP 的摘要并核验。检查阶段安装器会以操作员身份执行应用程序。摘要只能绑定内容，不能证明制作者可信。只安装可信应用，启动环境不要携带无关密钥。

在本地磁盘选择已有的可信父目录，使用新的实例根目录。始终使用同一账户。Linux 使用仅属主可访问的目录，Windows 使用固定 NTFS 卷并限制为属主与 SYSTEM 访问。避免目录联接、链接文件、共享目录和直接修改托管内容。维护前独立备份整个停机根目录、安装器、应用 ZIP 和可信摘要。不能孤立复制正在运行的数据库。

## 常规操作

用[开发包](f4-tools.zh-CN.md)生成应用 ZIP，或使用运行包内的 `applications/`。请替换 `DIR`、`R1.zip`、`R2.zip` 和小写摘要。每次用最近一次成功操作或 `status` 返回的 `selection` 替换 `CURRENT`。切换或卸载都会更新它。它与应用版本、业务记录版本各自独立。

```text
fons-install install --root DIR --package R1.zip --sha256 SHA1
fons-install status --root DIR
fons-install run --root DIR
fons-install upgrade --root DIR --expect CURRENT --package R2.zip --sha256 SHA2
fons-install status --root DIR
fons-install rollback --root DIR --expect CURRENT
fons-install uninstall --root DIR --expect CURRENT
fons-install install --root DIR --expect CURRENT --package R1.zip --sha256 SHA1
```

`run` 管理前台进程和标准输入输出。通过私有启动器传递应用凭据。维护前关闭标准输入并等待进程退出。禁止直接运行 `slots` 中的程序。启动器与子进程共同持有维护锁。前一进程退出前，第二个启动器即使只查状态也会收到占用错误并退出，请在停机后重试。数据库还有 Host 的独立锁文件，禁止删除。

支持命令模式的应用可在 `run` 的参数后追加 `--` 和应用参数。安装器会在其自有选项后插入选项结束标记。只有分隔符之后的业务参数会进入命令模式。标准模板默认拒绝额外参数。

操作员配置保存在 `config.json`，模板支持 `{"max_line_bytes":65536}`，取值范围 1,024 至 65,536。保持私有权限，使用无 BOM 的 UTF-8。配置在版本目录之外，卸载保留。变更配置格式前应另行备份。

## 切换与恢复

- 安装会校验独立 SHA-256、完整文件列表、逐文件摘要、目标平台和程序身份。两次启动探测成功后才出现新的实例根目录。安装结束没有常驻服务。
- 升级要求项目、模块、SDK 和模板一致，版号正好加一，且程序内容发生变化。安装器将停机 SQLite 数据库、伴随文件及 Web 资源复制到新目录，核对副本，传递旧程序摘要执行升级，再去掉摘要重启检查，刷盘后才切换 `state.json`。编辑器内容变化时，单独推进激活版本。原文件保持完整。
- 回退从旧程序和对应的封存数据创建新一代副本。`data_changed` 为真时，即使只读打开也可能已更新 Host 元数据。请比对新旧业务事件、停机、备份新状态并记录补录或对账方案。仅在获得授权后执行 `fons-install rollback --root DIR --expect CURRENT --reconciled DATA_SHA256 --reference TICKET`。使用当前精确的 `data_sha256` 和不含秘密的短跟踪号。该操作保留新版副本，记录跟踪号，**不会自动合并新增写入**。切换后必须验证补录结果。
- 卸载先记录停用状态，再移除已发布各代的托管程序文件。切换记录、数据副本和配置均保留。若 `cleanup_pending` 为真，用最新选择值再次执行卸载。重装要求使用原包的精确摘要及最新选择值，从保留数据的副本启动。没有清空数据命令。
- 超时或切换中断后先执行 `status`。以当前选中的一代为准，不按目录时间推断。`unselected` 统计 `slots` 内未引用的目录。中断也可能留下同级 `.fons-*` 目录或 `.state-*` 文件，请隔离供离线核查。安装器不会自动执行或选中它们。选择记录、程序或快照损坏时请使用已验证的停机备份，禁止手改选择记录。

候选版限制每包 64 MiB、单程序 48 MiB，每份数据副本 256 MiB 且不超过 2,048 个条目。为所有保留副本预留空间，在达到 64 代前离线迁移。这些上限适用于安装器。本轮验证进程中断，物理磁盘丢失、断电、外部数据库、多机高可用和 ARM64 仍在试点范围外。详见[生产发行要求](f4-production.zh-CN.md)。
