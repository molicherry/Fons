# 工作区协同备份与回退

[English](f3-recovery.md) | 简体中文

本离线工具适用于[工作区](f2-workspace.zh-CN.md)。另行保管原部署的确切程序及服务配置。处理器 Host 和 Wasm 制品使用 [F2a 恢复流程](f2a-recovery.zh-CN.md)。默认 `cmd/fons` 没有新增依赖或管理端点。

## 中断后先做什么

保持写入与外部派发停止。即使没有收到响应或命令以非零状态退出，发布也可能已完成。重试前按下表核查。[Linux 恢复实测](f3-stability.zh-CN.md#recovery)列出已演练的故障。

| 发生情况 | 首先核对 | 处置边界 |
| --- | --- | --- |
| 重启时丢失命令响应 | 用当前授权[逐笔查询原操作](#interrupted-http)。 | 权威源、窗口、身份或结果不确定时，暂停重发。 |
| 备份输出丢失 | 用独立保管的摘要[验证备份](#verify)。 | 没有可信摘要或验证失败，隔离此备份集，对仍停写的源重新备份。 |
| 恢复或清除输出丢失 | 首次启动前，用原目标与原操作 ID 运行 [`check-restore`](#check)。 | 无法核实发布就隔离全部目标。再次[恢复](#restore)只用全新目标。 |
| 会话断开或提交结果不明 | [逐项核查](#storage)主库、附加库和 Redis 事实。主库出错前，其他服务可能已提交。 | 不要续写部分恢复的目标或手工修改发布文件。用原发送键核对外部效果。 |
| 需要回退 | [确认副本是否已接收业务写入](#rollback)。 | 只要存在这种可能，先核清两边的差异再选择恢复点。不得同时开放两组写入者。 |

<a id="interrupted-http"></a>

### Host 重启后找回缺失的命令结果

在原部署上重启时，保留每笔结果未定的写入请求和操作 ID。断连情况和成功响应总数都无法指明哪些写入已经提交。核对部署与存储标识、新 Host 的 epoch 和权威源就绪状态。等待旧写入者失去写权限，核清仍在提交的事务。启用事实存储时，另行遵循[事实服务接管流程](f2-workspace.zh-CN.md)。

重新获得授权后，用 [Web API](web-v1.zh-CN.md) 查询 `GET /api/fons/v1/commands/example.transform.put/operations/{operation_id}`。核对返回的操作 ID。成功时检查结果与修订号，关闭此项未决请求。多笔写入中断时，先查完所有编号，再处理补发。浏览器在身份改变时可能清理本地草稿。

按该编号查询并通过鉴权，得到 `404 NOT_FOUND` 后，还要确认在同一权威库中确实缺失，且原窗口、绑定和权限仍然有效，才能按原编号、原内容补发。普通 404、窗口过期、绑定变化、权限错误、提交未定或切到恢复分支时，需单独核查。不要为消除未决状态另发新编号。[中断演练](../tests/f2/http_restart_linux_test.go)展示了测试环境使用的独立 SQL 核验。

[启用有序事件的 PostgreSQL 记录替换](f4-3.zh-CN.md)可能共享一次物理提交。丢失确认后，Host 还会拦截仍在排队的请求。收到 `COMMIT_UNKNOWN` 的操作可能已经落盘，也可能尚未写入。不能根据另一笔的响应推断本笔结果。[对账演练](../internal/workspace/group_reconcile_test.go)在重新打开主库后核对这两种结果，并覆盖一名调用者在返回确认时取消的情况。

## 准备维护窗口

用 Go 1.26.0 构建。新 Host 必须包含使用中的全部能力。恢复工具始终带两类可选能力的清单，仅在本地运行，不接受网络请求，也不会执行指定的源程序。 Windows 上，初始化、发布、运行、备份和恢复对应 Web 根目录须使用同一专用账户。Linux 上使用同一所有者和私有目录。参见[账户与停机核对清单](f2-workspace.zh-CN.md#shutdown)。

使用 Windows 服务时，停止已注册实例，把实际部署的 `fons-service.exe` 作为 `-host`。即使来自同一提交，单独构建的 `fons-workspace.exe` 摘要也不同。保留部署记录并与 SCM 配置核对路径。离线工具校验运维方指定文件的 Go 包路径、功能标签和内容，无法还原上一次实际执行的程序。校验与恢复时使用同一固定副本。恢复密钥只提供给离线工具。

```bash
go build -trimpath -tags fons_web,fons_data -o fons-workspace ./cmd/fons-workspace
go build -trimpath -tags fons_web,fons_data,fons_recovery -o fons-recovery ./cmd/fons-recovery
```

1. 使用私有本地目录、独立服务账号或等效访问控制。每次尝试都使用全新目标。原部署、新部署、备份集和外部证据分开存放。Windows 使用受限 ACL。禁止只复制运行中 SQLite 的主文件。
2. 停止流量与外部派发，核清结果未知的 SQL 提交。排空投递，完成退役确认和控制操作。核实每个数据源就绪，使用 Redis 事实库时确认已初始化。停止 Host，隔离所有参与数据库的其他客户端，包括监控工具。切换完成前始终隔离旧写入者。
3. 备份使用原服务引用。PostgreSQL 主库使用 `FONS_PRIMARY`，附加库使用登记的 `FONS_SOURCE_*`，事实库使用 `FONS_FACTS`。可丢弃缓存可以离线。交由密钥保管人另存带版本的 32 字节随机密钥，只给离线命令提供含 64 位十六进制值的 `FONS_RECOVERY_KEY`。分别保护密钥版本、可信摘要和加密备份集。

以下 Bash 示例用变量表示绝对路径和非敏感密钥标识。使用不同的操作 ID。`bundle` 和 `target` 指向的目录必须尚不存在。停写参数是运维方对隔离条件的确认，锁检查无法排除未受管的外部系统。

<a id="verify"></a>

## 创建并验证备份集

每一代均保存恢复密钥 ID、独立保管的清单摘要和精确 Host 摘要。轮换当前密钥后，旧备份仍绑定原版本。离线验证和恢复时，从独立保管处取回匹配的密钥。密钥不可用或认证失败时，停止操作，保持目标未启用。保留所有受支持恢复点需要的旧版本。[F4.3 演练](f4-3.zh-CN.md)在全新服务上验证两代备份，重查历史回执并核对原始回退副本。

```bash
./fons-recovery backup -root "$source" -bundle "$bundle" -host "$old_host" \
  -key-id "$key_id" -operation cut.001 -writers-stopped -pin-out "$receipt_dir"
```

使用 `-pin-out` 时，请在工作区和备份集以外、受独立保护的现有父目录下指定一个**尚不存在的目录**。工具会创建该目录，在最终发布 [backup/v1 清单](contracts/backup-v1.schema.json)前写入 `manifest.sha256`。请独立保管回执，优先选择另一台存储设备。仅有回执不能证明成功。通过 `pin=$(cat "$receipt_dir/manifest.sha256")` 读取摘要。若已收到响应，将包含 `sha256:` 前缀的完整值与 `manifest_digest` 核对，不一致就停止。

导出可选。如果省略该选项，请独立保存成功响应中的摘要。响应丢失时，用独立保留的摘要执行 `verify`。若摘要不可用或核验失败，隔离本次产物，从停写的部署重新备份。禁止从待验证的备份集中提取可信摘要。

```bash
./fons-recovery verify -bundle "$bundle" -key-id "$key_id" -pin "$pin" -host "$old_host"
```

验证无需服务连接。它检查完整文件集合、声明的制品与文件完整性、密钥版本、加密清单和各源快照。传 `-host` 会同时核对源程序。采集期间工具独占工作区并锁住所有 SQL 写入路径，通过 SQLite 在线备份纳入 WAL，通过有界 COPY 归档导出 PostgreSQL 表数据。所有快照完成后复核 Redis 内容。公开清单和已验证的 Web 代码保持可读。内部清单及数据分别用 AES-256-GCM 加密认证。单源明文上限 128 MiB，内部清单和公开清单各 2 MiB，每次调用限时两分钟。实际恢复时间取决于部署。

<a id="restore"></a>

## 隔离恢复

在独立环境将引用切换到专用的空 PostgreSQL 数据库和空的单机 Redis 事实服务，版本与持久化配置保持一致。启用全新缓存。禁止复用源端点。新实例保持隔离。PostgreSQL 通过编译内置迁移建表，只导入表数据，核实实际恢复行与控制账本。轮换前各库必须符合固定的所有权与历史。

```bash
./fons-recovery restore -root "$target" -bundle "$bundle" -host "$old_host" \
  -key-id "$key_id" -pin "$pin" -operation restore.001 -writers-stopped
unset FONS_RECOVERY_KEY
```

若 `pending_external` 大于零，在恢复和核验该次恢复时均添加 `-evidence FILE -evidence-pin sha256:…`。可信运维人员用原发送键独立查询实际目标。单独审批的 UTF-8 JSON 文件包含取值为 `effect-receipts/v1` 的 `schema_version`、等于可信备份摘要的 `manifest_digest` 和按任务 ID 排序的 `receipts`。每条记录含 `applied: true`、非敏感的 `reference`，以及 `request`。后者使用持久化发送记录的 `task_id`、十进制字符串 `attempt`、`policy`、`target_ref`、`idempotency_key` 和不带前缀的 64 位十六进制 `request_digest`。步骤键格式为 `storage.lineage.task_id.effect`，必须使用原谱系。整个文件上限 4 MiB。参见[持久化目标测试](../internal/workspace/recovery_external_test.go)。

每个待核对项都需要匹配的成功回执。摘要绑定证据字节，签发方仍是信任边界。缺少响应或查询结果不明确时，外部结果保持未知，恢复受阻。不得用新键重发，也不能假定回退 SQL 会撤销外部效果。标准工作区只提交本地计数任务。

工具先写 `recovery.intent`，再暂存数据，切换到新谱系、纪元和命令窗口，在副本安装 `fons.workspace/0002` 并让计数器授权失效。依次提交附加 SQL 库、主库和事实。重新连接目标，复核所有权、数据与制品，最后发布 `workspace.json`。仅有暂存的 `recovery.json` 不能启动。各服务独立提交，无法分布式回滚。中断后保持整组目标隔离。

回读时 PostgreSQL 可能仍列出刚确认提交的后端。新连接只等待该后端退出，最多 1 秒，仍受命令原有截止时间约束。出现其他客户端、预备事务或失去任一预留锁都会阻止回读。工具不会终止其他会话。遇到目标被占用时仍需隔离该目标，再次恢复必须使用全新目标。

<a id="check"></a>

## 核对丢失的恢复响应

保持所有写入停止。在副本首次启动前，安全地重新提供同一恢复密钥，使用**原来的**目标服务引用、源 Host、备份摘要、操作 ID 以及证据或清理参数。只更换子命令。

```bash
./fons-recovery check-restore -root "$target" -bundle "$bundle" -host "$old_host" \
  -key-id "$key_id" -pin "$pin" -operation restore.001 -writers-stopped
unset FONS_RECOVERY_KEY
```

核验成功后返回原始 `restore` 或 `purge-copy` 报告。工具先验证备份，再核对加密认证的 `recovery.aes`、意图、报告、启动文件、恢复后的所有权、完整 SQL 镜像以及启用的 Web 文件和持久化事实。核验不会启动 Host、补发缺失文件、重放效果或授予权限。此时允许 Redis 从持久化内容完全一致地重启。原恢复过程中 Redis 重启会阻断发布。

核验失败时不要切换。确认连接的是正确的隔离服务，排除访问故障后再核验。对于残缺、损坏、变化或已使用的目标，保持隔离并另选全新目标恢复。旧工具未生成封装凭据的副本无法用本命令核对。如果流量可能已到达副本，须先独立核清相关效果再决定回退点。

<a id="storage"></a>

## 排查存储或会话故障

SQLite 工作区打开失败时，保持停流。Host 会在失败后释放本地锁。重试前检查原目录、权限、可用空间与其他占用进程。所有者任期耗尽也可能返回 `INTERNAL` 与 `request.internal`，仅凭此错误无法判断原因。经只读检查确认耗尽后，隔离该副本，使用已核验的恢复点重新取得所有权。不得手工调低任期或覆盖 epoch。

保持 `workspace.db` 位于原私有目录内，使用只有一个链接的常规文件。离线操作前暂停文件同步程序和部署作业。不得把这个名称指向其他数据库。工具会在取得实例锁前检查本地路径，发布完成前再次检查文件标识。文件一经替换，即使内容相同，也可能使当前恢复点失效。

对已常规启动的原工作区，若请求返回 `DEPENDENCY_BLOCKED` 和 `source.offline`，先用 `source.status` 核对绑定、附加源标识和状态。主库可读或 PostgreSQL 已接受连接都不能证明附加源已就绪。排除连接、锁等待或准备失败的原因后，按[数据源操作说明](f2-workspace.zh-CN.md)向 `source.refresh` 提交原 `source_id`，核对 `ready`、原存储身份、新代次及原绑定。先读回业务记录并核清原操作回执，避免重复写入。带恢复谱系的副本在源未就绪时会拒绝启动。保持隔离，按上述 `check-restore` 的前提处理，不能用刷新替代离线核验。

无法建立 PostgreSQL 连接或检测到预留会话丢失时，`NOT_READY` 和 `recovery.sql-session` 要求排除原因后再尝试。检查服务器、凭据、数据库身份和隔离条件。工具不会在重连后续写未提交的事务。附加库可能已经提交，主库仍为空。继续隔离两者，再次恢复时使用全新的目标数据库。所有 SQL 提交均已确认时，仍须通过新连接完整回读才能发布。

工具在每次调用 `COMMIT` 前检查保留会话。如果此时服务器失效，先排除会话故障。若提交调用返回错误，遇到 `COMMIT_UNKNOWN` 和 `workspace.commit` 必须先核清结果。仅凭连接丢失或 WAL 写入失败无法区分这两种情况。应检查整套目标，包括更早提交的附加库。不能从主库报错推断全部目标为空。

超时时 PostgreSQL 的 `COMMIT` 或 Redis 的 `EXEC` 可能仍在传输中。命令返回 `COMMIT_UNKNOWN` 后，服务端仍可能提交。即使首次检查未发现记录，也要保持所有目标隔离。确认未决会话均已结束，再用独立连接核对附加库、主库与事实服务。单笔事务或回执已经落库仍不足以切换。须对尚未使用的发布结果成功执行 `check-restore`。若发布不完整，隔离整套目标，另选全新目标恢复。

若 `check-restore` 无法核对已恢复的事实，`NOT_READY` 与 `recovery.restored-facts` 可能表示服务不可用。核对目标并恢复连接后，再次执行同一只读核验。保留原备份、独立摘要与未启用的副本。这一路径下，工具向标准错误写入一个 JSON 错误，标准输出保持为空。

离线命令会隐藏路径、系统错误和服务细节。最终发布前若检测到空间、配额或单文件大小限制，返回 `RESOURCE_EXHAUSTED` 和 `recovery.storage-limit`。设备读写故障或写保护可能返回 `NOT_READY` 和 `recovery.io`。排除原因后再重新尝试。驱动可能隐藏原因，仍有可能返回 `INTERNAL`。若提交或最终标记可能已生效，优先返回 `COMMIT_UNKNOWN`，应先核清结果。

1. 保持停写，隔离本次用过的全部目标。记录操作 ID、时间、阶段、公开错误码和原因。诊断输出中不要包含密钥或连接串。
2. 核实目录所有权和访问权限、剩余空间、配额、服务账户的单文件大小上限及数据库可用性。Linux 可在启动命令的 Shell 中检查 `ulimit -f`，或检查服务管理器配置的上限。为临时文件、日志和整组数据预留空间。
3. 缺少 `manifest.json` 的备份目录不完整。缺少 `workspace.json` 的目标无法启动。禁止手工补写标记、从其他运行复制标记或删除 `recovery.intent` 绕过保护。发布或提交结果不确定时，先对照可信摘要、实际服务状态和最终文件逐项核清。
4. 故障处理后，用独立保存的摘要对完好备份集运行 `verify`。再次尝试请使用全新目录和空目标服务。决定切换前保持原部署隔离。

<a id="rollback"></a>

## 切换或回退

用 `serve -root "$target"` 启动新版 Host，暂不接入流量。按启用情况检查 `status`、`web.status`、`record.result`、`event.status` 和 `execution.status`。核对待处理工作。用当前修订号执行 `task.grant`，只对已授权且阻塞的任务执行 `task.resume`。使用 `facts.inspect` 和 `facts.review` 检查 Redis，独立核对后再执行 `facts.open`。旧 Redis 写入者和旧命令窗口不能发起新写入。核实真实客户端访问，只开放一组写入者。

恢复流量前若需回退，停止隔离副本，同时切回旧程序、原目录和原服务引用。旧 Host 会拒绝升级副本。接收新业务写入后若需回退，先将两组部署置于维护状态，核清差异，再选择新的恢复点。直接启动原副本会遗漏新事实。

通过本地 `record.cleanup` 传入 `storage_identity`，按 Host 时钟释放到期回执。恢复后的工作区可在 `event.status` 和 `event.retire` 中传入验证报告里的 `source_namespace`，仅限同一物理源。仍执行 24 小时窗口、批次上限和消费者确认。保留历史流下限与累计效果计数。边界见[决策记录](notes/implemented/architecture/2026-12-24-workspace-recovery.zh-CN.md)。

## 从隔离副本中移除示例记录

只有管理员明确授权在全新副本移除 `example.transform` 的全部记录时，才使用 `purge-copy`。停用和普通恢复均保留数据。核对源 Host、可信清单摘要、`verify` 输出的 `verified_databases[0].ref.storage_identity` 和正数 `records`。单一主库的命令回执须已按正常保留期限通过 `record.cleanup` 清理。工具不会为满足条件推进时钟。

保持服务隔离，满足全部恢复前提。该动作拒绝附加库、Web 运行时、事件、缓存、事实库、控制操作记录、活动任务、调度和外部任务步骤。只允许保留无关且已成功的本地计数任务。使用全新根目录，PostgreSQL 还须使用全新空库。

```bash
./fons-recovery purge-copy -root "$new_target" -bundle "$bundle" -host "$old_host" \
  -key-id "$key_id" -pin "$pin" -operation purge.001 -writers-stopped \
  -owner example.transform -storage "$storage_id" -expect-rows "$record_count"
unset FONS_RECOVERY_KEY
```

报告的 `verified_databases` 描述备份源。对照批准范围检查 `purged.removed` 和 `purged.removed_revisions`。工具在新连接上验证记录数为零，并保留迁移和其他所有者数据。旧部署和备份仍包含原始数据，对这些副本另行执行保留策略。参见[所有者清除决策](notes/implemented/architecture/2026-12-24-owner-copy.zh-CN.md)。
