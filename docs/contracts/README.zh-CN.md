# Fons 详细设计契约附件

[English](README.md) | 简体中文

版本 0.2，更新于 2026-12-23。共享契约约束对应实现。F2 检查离线解析 Web 引用，并将两种方言下启用的 SQL 组与实际迁移逐项核对。

这些文件将详细设计的部分字段约束表示为可解析的 Schema、SQL 和固定样例。实现应以相同语义落实，不把设计 SQL 直接认作已经具备版本迁移、所有权取得或故障恢复的安装脚本。文档状态与尚需运行验证的条件见[详细设计交付索引](../detailed-design/README.zh-CN.md)。

| 附件 | 对应设计 | 检查边界 |
| --- | --- | --- |
| [控制表 SQLite DDL](core-control.sqlite.sql) | [内核](../detailed-design/core.zh-CN.md) | 字段、键、约束、索引；不执行接管、迁移或业务提交协议 |
| [内核固定样例](core-examples.json) | 内核管理协议、摘要与幂等 | 输入、规范化结果及预期值；不是运行报告 |
| [插件 manifest Schema](plugin-manifest.schema.json) | [处理插件](../detailed-design/plugins.zh-CN.md) | 字段与结构；授权、文件内容、来源信任和跨字段语义仍须相应检查 |
| [processor/v1 Schema](processor-v1.schema.json) | Wasm 请求/响应 | 信封及字段；不证明 guest/import 工具链与取消行为可行 |
| [Web 贡献 Schema](web-contribution.schema.json) | [Web](../detailed-design/web.zh-CN.md) | UI 贡献与相关清单字段；不证明 React 共享运行时已通过 |
| [持久执行 SQLite DDL](data-execution.sqlite.sql)、[PG DDL](data-execution.postgres.sql) | [数据源与持久执行](../detailed-design/data-execution.zh-CN.md) | 注册、所有权、事件、任务等持久模型；不提供跨源原子性 |
| [备份清单 Schema](backup-v1.schema.json) | 联合备份与恢复 | 清单结构；摘要、密钥可恢复性与数据一致性须独立核验 |
| [契约样例目录](examples) | 各 Schema 的正反例 | valid/invalid 表示设计预期，语义拒绝不一定能只靠 Schema 表达 |

JSON Schema 使用 Draft 2020-12。实现选用的校验器须声明所支持的 dialect 与关键字，固定依赖版本，并通过仓库样例和验收中的边界变体。外部 `$ref` 默认不允许在生产验证时任意联网解析；项目 Schema 相互引用使用固定版本的本地注册表。`$id` 是 Schema 标识，不是可假定已经上线的服务地址。

JSON 重复键必须由解析器在生成对象前拒绝，Schema 无法恢复已经被解析器覆盖的键。UTF-8 字节限制、request digest、路径规范化、release 摘要、内容相同与不相同的幂等重投、revision 及授权等语义要求按正文执行；通过 Schema 不等于可以提交或激活。

字段表、Schema、DDL 与示例发生冲突时，阻塞对应交接项并一并修正，不允许分别维护相互矛盾的“文档版”和“实现版”。检查设计 SQL 能否在内存数据库创建，只证明语法/部分约束成立，不证明指定驱动、WAL、锁、epoch 或四平台文件行为已经通过验收。
