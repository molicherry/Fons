# 嵌入本机 Fons Host

[English](go-preview.md) | 简体中文

[笔记应用](../examples/notebook/go.mod)是独立 Go 项目。它只从 Fons 导入[契约](../sdk/go/module.go)与[装配包](../sdk/host/host.go)。F3 预览使用 Go 1.26.0，每个 Host 使用一个本机 SQLite 文件。构建时固定源码版本。SDK 分发和 API 冻结仍在 F4。

## 运行笔记应用

在已缓存依赖的临时检出目录中运行。开发时 `go.mod` 的替换项指向本地仓库。以下 Linux 示例使用私有目录。两个临时凭据只在本机环境和管道中传递。真实部署应使用凭据提供方。

```sh
cd examples/notebook
export GOWORK=off GOTOOLCHAIN=local
dir=$(mktemp -d)
go build -mod=readonly -trimpath -buildvcs=false -ldflags="-s -w" -o "$dir/notebook" .
export NOTEBOOK_EDITOR=$(openssl rand -hex 32)
export NOTEBOOK_READER=$(openssl rand -hex 32)
printf '{"action":"query","name":"example.workspace.get","token":"%s","data":{"record_id":"one"}}\n' "$NOTEBOOK_READER" |
  "$dir/notebook" -db "$dir/notes.db" -create
unset NOTEBOOK_EDITOR NOTEBOOK_READER
```

第一行报告就绪，之后每个请求行对应一个响应。输入结束后排空 Host。重开时省略 `-create`。`new` 接收命令名和输入并返回操作号。`invoke` 接收相同字段并加上 `operation_id`。`result` 接收命令名、操作号和目标。`query` 接收投影名和目标。每行单独携带 `token`，可设置不超过 3,000 的 `timeout_ms`。适配器拒绝达到扫描器 64 KiB 限制的消息。示例授权期限为一小时。参阅[处理器](../examples/notebook/main.go)及[输入契约](../examples/notebook/journal.go)。

## 构建应用

1. 向 `host.Open` 提供应用 ID、SDK 协议、制品修订号、固定数据库路径和模块。只对不存在的文件使用 `Create`。提供本地、线程安全的认证与授权函数。凭据留在适配器内部。通过 `ChangeAccess` 执行与提交有序的短内存更新。

2. 声明显式模块版本、必要依赖与追加式迁移脚本。通过 `Scope` 注册有界工作与清理回调。启动回调接收该代的上下文。用 `Close` 停止准入，超时后可再次调用等待同一次排空。回调必须实际退出才能释放资源。

3. 配对命令和投影，访问模式为 `deployment`，重试窗口为 1 秒至 30 天。用 `host.Decode` 严格校验 JSON，规范默认值并解析准确目标。计划阶段可经 `Lookup` 读取该所有者的投影。返回可确定判断缺失或版本的证据。计划不能更改原目标或丢弃约束读取。

4. 可信仓储使用占位符绑定参数。每次 `Scan` 执行一个 SELECT，每次 `Exec` 执行一个 INSERT、UPDATE 或 DELETE。在所有者 SQL 内校验目标和 CAS。回调不能延长事务生存期。可信 Go 模块共享进程和数据库，表归属需要代码审查。绝不能接收请求提供的 SQL。

5. 重试沿用操作号和输入，查询回执时使用原目标。从 `*fons.Error` 读取重试指令。提交未决时排空并重开原槽位，随后核查回执。不可重新生成缺失的窗口。输入和结果上限为 64 KiB。每个 Host 最多同时接收 32 次调用，期限为 3 秒，超限明确拒绝。

## 离线升级

停止旧进程。保留不可变的旧可执行文件和一致的已关闭数据库，包括可能仍存在的 WAL。原件保持离线。只操作独立副本。把 `Revision` 增加一，`UpgradeFrom` 由 `sha256:` 和旧程序摘要组成。保持模块、依赖、命令、投影和窗口声明不变，仅追加所有者迁移。中断可能留下新结构和旧选择。用同一候选程序和原摘要重开该副本。若选择已推进，重开时省略原摘要。切流前验证数据和回执。失败后放弃候选副本，重启完好的原程序和原库。离线副本不能恢复切流后产生的新写入。
