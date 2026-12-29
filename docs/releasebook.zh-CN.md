# Releasebook • 本地验收台账

[English](releasebook.md) | 简体中文

[Releasebook](../pilots/releasebook) 是首个进入实际使用试点的 Fons 应用。它登记 `molicherry/Fons` 的工作流运行记录，供操作员逐项复核证据。它不能决定或触发发布，不连接 GitHub，不下载制品，不保存 API 密钥，不迁移 Talus 数据。提交前应由可信采集方核实来源。

## 启动私有台账

使用[运行包](f4-quick.zh-CN.md)，参照[安装步骤](f4-install.zh-CN.md)。新建实例可直接安装第 2 版。演练迁移时先装第 1 版，导入记录后升至第 2 版。沿用同一实例根目录并保存原始 ZIP。

由可信本地启动器通过 `FONS_INTAKE_TOKEN` 和 `FONS_REVIEW_TOKEN` 分别提供两个不同的 32 字节随机密钥，编码为小写十六进制。这两个进程密钥在 Host 存活期间定义两个角色。单次操作时启动器还要将 `FONS_CALLER_TOKEN` 设为调用方凭据。令牌不得写入参数、源码、回执或终端记录。部署属主控制进程，可以提供两个密钥。试点验证 Host 内的角色隔离。若要实现独立人员审批，还需外部身份系统。

每次调用可执行一条操作命令。替换 `DIR`、`ID` 和可执行文件路径。以下示例使用 shell 重定向。Windows 可通过管道向 `fons-install.exe` 输入 UTF-8 JSON。

```sh
fons-install run --root DIR -- import < observations.json
fons-install run --root DIR -- queue pending
fons-install run --root DIR -- show ID
fons-install run --root DIR -- review < decision.json
fons-install run --root DIR -- audit ID
fons-install run --root DIR -- queue confirmed
```

- **登记**接受 1 至 128 条记录的数组，总长不超过 65,536 字节。见[真实输入样本](../pilots/releasebook/observations.json)。每次运行需提供编号、名称、完整提交、结果、1 至 16 个不同任务编号和最多 16 项制品描述。编号使用十进制字符串，原始 Actions ZIP 的 SHA-256 使用小写十六进制。不得提交日志、凭据或客户记录。
- **队列与详情**对两个角色开放。`queue` 按运行编号字符串排序，每页最多 20 条。将本页最后一个编号作为第二个参数可请求下一页。可选状态是 `pending`、`confirmed` 或 `flagged`。复核前通过 `show ID` 阅读记录。`evidence_sha256` 标识整条规范化观察记录，与单个制品的摘要含义不同。
- **复核**要求复核者凭据。使用下面格式的 JSON 对象，核验后再替换摘要和原因。失败或取消的工作流只能标为需关注。提交的版本和摘要必须与待复核记录匹配。换新操作编号再次决定会失败。原始观察记录不会被改写。

```json
{
  "run_id": "52442317141",
  "expected_revision": "1",
  "evidence_sha256": "REPLACE_WITH_THE_OBSERVATION_DIGEST",
  "state": "confirmed",
  "reason": "Matched public workflow metadata"
}
```

### 恢复与集成

导入器先校验整个数组。每次工作流独立提交。完全相同的记录会跳过，包括已复核的记录。同一编号下内容不同会停止批次。请在外部核对差异，再重试内容不变的记录。批次失败时不能假定此前没有写入。

写入前先输出一行 JSON，包含分配的操作编号，随后输出回执。若响应丢失，先用 `audit ID` 检查，再核对原操作回执。重试窗口为 24 小时。省略应用参数可使用[私有 JSON 管道](f4-tools.zh-CN.md)。命令名为 `ledger.intake` 和 `ledger.review`，对应查询为 `ledger.get` 和 `ledger.audit`。单条记录和回执的目标为 `{"run_id":"52442317141"}`。列表查询使用 `{"state":"pending"}`，可选 `after`。

[应用仓储](../pilots/releasebook/repository.go)自行管理 SQLite 表结构，第 2 版追加队列索引。写入时在同一事务中核对状态、摘要和版本，并写入审计事件与回执。每条已登记记录有一个登记事件，最多一个复核事件。没有后台任务自动清理这些记录。请根据本地保留规则及安装器容量限制归档，维护期间应用保持停机。

开发[独立 Go 模块](../pilots/releasebook/go.mod)时，将项目复制到框架仓库外，按[开发指南](f4-tools.zh-CN.md)运行 `fons doctor`、`fons test` 和 `fons package`。[原生验收](../tooling/operations.py)构建两版应用，导入上一轮 F4 观察数据，核对升级和重启前后的回执、队列查询计划及 SQLite 完整性。测试决定与真实元数据复核使用不同的私有实例根目录。
