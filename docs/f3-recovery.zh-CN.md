# 工作区协同备份与回退

[English](f3-recovery.md) | 简体中文

本离线工具适用于[工作区](f2-workspace.zh-CN.md)。另行保管原部署的确切程序及服务配置。处理器 Host 和 Wasm 制品使用 [F2a 恢复流程](f2a-recovery.zh-CN.md)。默认 `cmd/fons` 没有新增依赖或管理端点。

## 准备维护窗口

用 Go 1.26.0 构建。新 Host 必须包含使用中的全部能力。恢复工具始终带两类可选能力的清单，仅在本地运行，不接受网络请求，也不会执行指定的源程序。

```bash
go build -trimpath -tags fons_web,fons_data -o fons-workspace ./cmd/fons-workspace
go build -trimpath -tags fons_web,fons_data,fons_recovery -o fons-recovery ./cmd/fons-recovery
```

1. 使用私有本地目录、独立服务账号或等效访问控制。每次尝试都使用全新目标。原部署、新部署、备份集和外部证据分开存放。Windows 使用受限 ACL。禁止只复制运行中 SQLite 的主文件。
2. 停止流量与外部派发，核清结果未知的 SQL 提交。排空投递，完成退役确认和控制操作。核实每个数据源就绪，使用 Redis 事实库时确认已初始化。停止 Host，隔离所有参与数据库的其他客户端，包括监控工具。切换完成前始终隔离旧写入者。
3. 备份使用原服务引用。PostgreSQL 主库使用 `FONS_PRIMARY`，附加库使用登记的 `FONS_SOURCE_*`，事实库使用 `FONS_FACTS`。可丢弃缓存可以离线。交由密钥保管人另存带版本的 32 字节随机密钥，只给离线命令提供含 64 位十六进制值的 `FONS_RECOVERY_KEY`。分别保护密钥版本、可信摘要和加密备份集。

以下 Bash 示例用变量表示绝对路径和非敏感密钥标识。使用不同的操作 ID。`bundle` 和 `target` 指向的目录必须尚不存在。停写参数是运维方对隔离条件的确认，锁检查无法排除未受管的外部系统。

## 创建并验证备份集

```bash
./fons-recovery backup -root "$source" -bundle "$bundle" -host "$old_host" \
  -key-id "$key_id" -operation cut.001 -writers-stopped
```

将成功输出的 `manifest_digest` 另存为 `pin`，包含 `sha256:` 前缀。恢复时不能从待恢复介质本身提取可信值。可用备份集须有最后发布的 [backup/v1 清单](contracts/backup-v1.schema.json)。缺失标记或发布结果未知时先核查。

```bash
./fons-recovery verify -bundle "$bundle" -key-id "$key_id" -pin "$pin" -host "$old_host"
```

验证无需服务连接。它检查完整文件集合、声明的制品与文件完整性、密钥版本、加密清单和各源快照。传 `-host` 会同时核对源程序。采集期间工具独占工作区并锁住所有 SQL 写入路径，通过 SQLite 在线备份纳入 WAL，通过有界 COPY 归档导出 PostgreSQL 表数据。所有快照完成后复核 Redis 内容。公开清单和已验证的 Web 代码保持可读。内部清单及数据分别用 AES-256-GCM 加密认证。单源明文上限 128 MiB，内部清单和公开清单各 2 MiB，每次调用限时两分钟。实际恢复时间取决于部署。

## 隔离恢复

在独立环境将引用切换到专用的空 PostgreSQL 数据库和空的单机 Redis 事实服务，版本与持久化配置保持一致。启用全新缓存。禁止复用源端点。新实例保持隔离。PostgreSQL 通过编译内置迁移建表，只导入表数据，核实实际恢复行与控制账本。轮换前各库必须符合固定的所有权与历史。

```bash
./fons-recovery restore -root "$target" -bundle "$bundle" -host "$old_host" \
  -key-id "$key_id" -pin "$pin" -operation restore.001 -writers-stopped
unset FONS_RECOVERY_KEY
```

若 `pending_external` 大于零，仅在恢复时添加 `-evidence FILE -evidence-pin sha256:…`。可信运维人员用原发送键独立查询实际目标。单独审批的 UTF-8 JSON 文件包含取值为 `effect-receipts/v1` 的 `schema_version`、等于可信备份摘要的 `manifest_digest` 和按任务 ID 排序的 `receipts`。每条记录含 `applied: true`、非敏感的 `reference`，以及 `request`。后者使用持久化发送记录的 `task_id`、十进制字符串 `attempt`、`policy`、`target_ref`、`idempotency_key` 和不带前缀的 64 位十六进制 `request_digest`。步骤键格式为 `storage.lineage.task_id.effect`，必须使用原谱系。整个文件上限 4 MiB。参见[持久化目标测试](../internal/workspace/recovery_external_test.go)。

每个待核对项都需要匹配的成功回执。摘要绑定证据字节，签发方仍是信任边界。缺少响应或查询结果不明确时，外部结果保持未知，恢复受阻。不得用新键重发，也不能假定回退 SQL 会撤销外部效果。标准工作区只提交本地计数任务。

工具先写 `recovery.intent`，再暂存数据，切换到新谱系、纪元和命令窗口，在副本安装 `fons.workspace/0002` 并让计数器授权失效。依次提交附加 SQL 库、主库和事实。重新连接目标，复核所有权、数据与制品，最后发布 `workspace.json`。仅有暂存的 `recovery.json` 不能启动。各服务独立提交，无法分布式回滚。中断后隔离整组目标，使用新目标重做。发布结果未知时，对照可信摘要检查最终配置、所有权和报告，判定是否完成。

## 切换或回退

用 `serve -root "$target"` 启动新版 Host，暂不接入流量。按启用情况检查 `status`、`web.status`、`record.result`、`event.status` 和 `execution.status`。核对待处理工作。用当前修订号执行 `task.grant`，只对已授权且阻塞的任务执行 `task.resume`。使用 `facts.inspect` 和 `facts.review` 检查 Redis，独立核对后再执行 `facts.open`。旧 Redis 写入者和旧命令窗口不能发起新写入。核实真实客户端访问，只开放一组写入者。

恢复流量前若需回退，停止隔离副本，同时切回旧程序、原目录和原服务引用。旧 Host 会拒绝升级副本。接收新业务写入后若需回退，先将两组部署置于维护状态，核清差异，再选择新的恢复点。直接启动原副本会遗漏新事实。

通过本地 `record.cleanup` 传入 `storage_identity`，按 Host 时钟释放到期回执。恢复后的工作区可在 `event.status` 和 `event.retire` 中传入验证报告里的 `source_namespace`，仅限同一物理源。仍执行 24 小时窗口、批次上限和消费者确认。保留历史流下限与累计效果计数。边界见[决策记录](notes/implemented/architecture/2026-12-24-workspace-recovery.zh-CN.md)。
