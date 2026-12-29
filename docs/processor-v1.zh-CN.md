# processor/v1 线协议

[English](processor-v1.md) | 简体中文

依据[原生验收结果](f2a-acceptance.zh-CN.md)，processor/v1 线协议已在 Linux amd64 和 Windows Server 2022 amd64 的 `fons_wasm` 可选 Host 上冻结。[ABI 配置](contracts/processor-v1.abi.json)、[分方向 JSON Schema](contracts/processor-v1.schema.json) 与[兼容向量](contracts/examples/processor-v1.vectors.json)共同定义线协议。[示例业务模块](f2a-processors.zh-CN.md)分别控制业务值、授权、计划类型和持久化。其 release 标识覆盖整个不可变制品包。独立兼容夹具使用编译后的模块摘要作为合成 release 标识。

## 调用命令

构建 wasm32 WASI Preview 1 命令，导出 `memory` 和 `_start() -> ()`，在模块内定义内存。隐式启动段、非函数导入、未知模块或名称、任一参数或返回类型不符都会被拒绝。机器配置列出允许的 16 个 WASI 函数和 4 个查询函数，插件可按需导入子集。Host 不传入目录、网络套接字、环境机密或数据库句柄。

编译后的同一 release 可供多次调用。每次调用使用全新匿名实例。从 stdin 读取一个 `$defs/request` 直至 EOF，向 stdout 写出一个 `$defs/response`，保持 `invocation_id` 和 `abi` 原值。正常返回或退出码为零才有可能成功。预算内的 stderr 由 Host 丢弃。即使已打印成功响应，trap、超时、取消、查询失败或输出超限也会使调用失败。

使用严格 UTF-8，字段名区分大小写且不重复。拒绝未知信封字段、第二个文档、未配对的代理项及深度超过 64 的值，根节点深度为零。JSON 数字仅允许 ±(2^53 − 1) 范围内的规范整数字面量。int64 使用十进制字符串，修订号为不超过 9223372036854775807 的正整数字符串。二进制字段使用带填充的标准 base64，解码后按业务契约检查长度。兼容夹具中的四字节上限仅适用于该夹具。

成功响应必须有 `result`，只有已登记的业务模块可以接受 `plan`。失败响应必须有 `error`，禁止出现 `result` 和 `plan`，即使值为 null 也不行。示例接受 `rejected` 错误码，要求字符串消息，`details` 只能省略或为空对象。公开诊断使用 Host 的脱敏消息。插件无权宣告已提交、重试策略或授权。

## 使用只读导入

所有参数和返回值均为 i32。模块名为 `fons_query_v1`。地址和长度按无符号 wasm32 解释，返回码和句柄按有符号整数解释。

| 函数 | 成功结果 |
| --- | --- |
| `query_open(ptr, len)` | 复制 `$defs/queryRequest` 并执行一次。返回当前调用专属的正整数句柄，指向不可变 `$defs/queryResponse`。 |
| `query_len(handle)` | 返回已编码响应的准确字节数。 |
| `query_read(handle, ptr, capacity)` | 写入完整响应并返回字节数。缓冲区不足时不写入任何字节，重试读取同一结果。 |
| `query_close(handle)` | 返回零并释放响应，保留 Host 的依赖记录和累计计数。 |

传输码 `-1` 表示内存或请求无效，含请求超过 4096 字节。`-2` 表示缓冲区不足。`-3` 表示句柄无效、跨实例或已关闭。`-4` 表示尝试次数、句柄或响应预算超限。`-5` 表示取消。`-6` 表示 Host 失败。查询被拒、获准读取的记录不存在或业务冲突，可返回包含 `FORBIDDEN`、`NOT_FOUND` 或 `CONFLICT` 的可读错误。即使插件忽略该错误，Host 仍拒绝此次写入。可能泄漏对象是否存在的查询必须先授权。

## 验证兼容性

线协议上限为模块 8 MiB、512 个 64 KiB 内存页、stdin 和 stdout 各 64 KiB、stderr 8 KiB、查询尝试 8 次、同时打开 4 个句柄、累计查询响应 64 KiB。[Host 调度与截止时间](../tests/f2a/budgets.json)属于单独的运行限制。

使用 Go 1.26.0 运行 `go test -count=1 -tags fons_wasm ./internal/plugin/wasm -run TestProcessorV1` 和[原生验证脚本](f2a-processors.zh-CN.md#协议兼容性)。[独立插件](../examples/processors/compat/main.go)仅使用标准库，不依赖 Host 类型。测试锁定配置原始字节的 SHA-256，核对引用文件、完整导入签名、预算及实际行为。不兼容变更须使用新的 ABI 标识和配套向量。公共 SDK、安装器、分发和 ARM64 仍需单独验收。

[Host 编译器](../internal/plugin/wasm/initialization.go)验证原始模块及导入后，可合并静态主动数据段，保留全部代码、数据写入顺序和初始内存字节。能访问数据索引、存在被动段、偏移不受支持或初始镜像过于稀疏时，使用原始表示。Host 对临时编译输入再次校验。磁盘制品、导出项和固定摘要保持不变。

对于初始内存为 2 至 4 MiB 且上限至少为 4 MiB 的插件，可选 Host 可以[复用底层存储](../internal/plugin/wasm/memory.go)。每个实例在初始化前独享已清零的内存。模块关闭且调用结束后，Host 清空整块 4 MiB 内存，才允许再次使用。最多保留四块，最后一个已编译程序回收时丢弃。扩容后的大块内存用完即丢弃。插件实例、句柄和权限均不复用。
