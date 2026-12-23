# F1 SQLite 无界面应用

[English](f1-headless.md) | 简体中文

F1 现已有可运行的本地应用：初始化 SQLite、启动单个前台 Host、转换文本、原子保存结果和回执、查询，并在重启后恢复。这是 CORE-10 的内部实现，尚未发布 Go SDK。组合根把示例注入内核，内核不导入业务规则或 SQLite。

维护者于 2026-11-06 明确当前产品没有 ARM64 要求，故暂缓 ARM64。Linux amd64 与 Windows Server 2022 amd64 现已通过[原生 CI 执行](https://github.com/molicherry/Fons/actions/runs/43073428294)，包括普通账户 SID／ACL 拒绝用例。两个 ARM64 目标均暂缓，F0 原 Windows arm64 结果保留 blocked。本次限定范围交付不等于原四平台 F1/F3/F4 退出条件全部满足，也不改写历史证据。

本文针对默认构建和第 1 版数据库结构。[可选处理器](f2a-processors.zh-CN.md)需要单独构建并显式执行单向升级。请为该示例使用新数据库。

## 运行应用

使用 **Go 1.26.0**、本地文件系统和根 `go.mod`／`go.sum` 锁定的依赖。根模块独立于 `prototypes/f0`。Node.js 22+ 仅用于开发验证；以下 Python 3 只从 JSON 响应提取 ID，不是 Host 依赖。

```sh
mkdir -p bin
GOTOOLCHAIN=local go build -o bin/fons ./cmd/fons
bin/fons --config var/demo/fons.json init --app-id demo --database sqlite --location app.sqlite
bin/fons --config var/demo/fons.json start
```

`start` 在前台运行，后续命令使用另一终端。相对数据库路径以启动配置所在目录为基准。初始化与恢复在创建存储前拒绝配置与数据库、锁、WAL／SHM／journal 或管理 socket 的规范路径碰撞；配置与数据库均不支持硬链接。启动 JSON 有版本，按不覆盖方式发布并同步文件与父目录，仅含应用 ID、驱动和位置；普通选择以 SQLite 为准，不从配置文件覆盖。

```sh
cat > /tmp/fons-input.json <<'JSON'
{"record_id":"r-1","expected_revision":"0","text":"  ab中 c  "}
JSON
cat > /tmp/fons-target.json <<'JSON'
{"record_id":"r-1"}
JSON
bin/fons --config var/demo/fons.json status
bin/fons --config var/demo/fons.json command new-id \
  --command example.transform.put --contract-version 1.0.0 \
  --input /tmp/fons-input.json --json > /tmp/fons-id.json
FONS_OPERATION_ID=$(python3 -c 'import json; print(json.load(open("/tmp/fons-id.json"))["result"]["operation_id"])')
bin/fons --config var/demo/fons.json command invoke \
  --command example.transform.put --contract-version 1.0.0 \
  --operation-id "$FONS_OPERATION_ID" --input /tmp/fons-input.json
bin/fons --config var/demo/fons.json query invoke \
  --query example.transform.get --contract-version 1.0.0 --input /tmp/fons-target.json
bin/fons --config var/demo/fons.json command result \
  --command example.transform.put --operation-id "$FONS_OPERATION_ID" --input /tmp/fons-target.json
```

结果为 `AB中 C`，revision 为 `"1"`。用相同 ID 和输入重放会返回原结果；相同 ID 改内容会冲突。更新必须携带当前 revision，两条预期 revision=`"1"` 的请求只会有一个成功，最终 revision=`"2"`。只去除首尾 ASCII U+0020 空格并将 ASCII a–z 转大写，其他 Unicode、制表符和换行保留。输入文本最多 1024 UTF-8 字节。

`command new-id` 是显式只读辅助命令：读取已授权窗口元数据并在客户端分配 79 字节 ID，不执行业务。重试始终保留 ID 和原输入。写请求响应丢失时返回 `COMMIT_UNKNOWN`、retry=`reconcile` 并保留操作 ID；应查询原回执，或沿同源幂等路径重试原命令。回执暂时不存在不能单独证明回滚；新 Host 在开放写入前建立所有权屏障。

## 管理与恢复

```sh
bin/fons --config var/demo/fons.json module preview --module example.transform --desired disabled
bin/fons --config var/demo/fons.json module set --module example.transform \
  --desired disabled --expected-revision 1 --operation-id disable-example-1 --wait-ms 5000
bin/fons --config var/demo/fons.json operation get --operation-id disable-example-1
bin/fons --config var/demo/fons.json stop --timeout-ms 5000
```

停止响应仅确认 `accepted=true`、`effective=false`、state=`stopping`；前台进程实际退出后才报告最终完成，不能把接收响应当作所有权已释放。第二 Host 和离线维护获取同一归一化固定槽锁。Linux socket 目录／文件权限为 0700／0600，并校验 peer UID；Windows 管道使用显式账户 SID／SYSTEM ACL。默认没有远程管理监听。示例显式使用本地部署身份授权，不创建虚构用户表。

使用 `start --recovery` 只启用管理、不启动示例。它验证兼容控制存储，不运行业务迁移或暗中替换 release，因此业务 checksum／release 不兼容时仍可诊断；控制存储本身不兼容仍需维护。`module set` 可以保存修复后的选择；恢复模式启用模块时操作保持非终态，直到正常启动建立实际实例。后续修复可取代旧 pending 变更，旧操作明确记为 failed，不能永远阻断恢复或假称曾经生效。

release 用初始化时实际可执行文件的 SHA-256 标识。重启和普通恢复使用同一文件。默认构建拒绝 release 不匹配。升级到可选构建时可[从快照显式切换到新库并保留回退点](f2a-recovery.zh-CN.md)。禁用保留业务数据、回执和迁移历史。

CLI 输入只来自 `--input PATH` 或 `--input -` 的标准输入；全部参数见 `--help`。`--json` 输出单个 `fons-control/v1` 响应。离线迁移输出实际持久操作状态，failed 重放不会改报成功；待核对状态保留操作 ID，退出 6。退出码：0=成功／明确接收，2=输入／版本，3=权限，4=冲突，5=就绪／所有权，6=需核对结果，1=其他失败。轮询超时保留原操作 ID 和 pending 结果。

## 单库维护

确认前台 Host 已实际停止后：

```sh
bin/fons --config var/demo/fons.json database migrate \
  --source primary --owner example.transform --operation-id verify-schema-1 --offline
bin/fons --config var/demo/fons.json database backup --out var/backup-1 --operation-id backup-1
bin/fons --config var/restored/fons.json database restore \
  --bundle var/backup-1 --location app.sqlite
bin/fons --config var/restored/fons.json start
```

备份使用 SQLite 快照 API，包含已提交 WAL 内容，最后发布 manifest；没有 `manifest.json` 的目录不算完整备份。本轮维护流程上限为 64 MiB，备份目录须为新建或空目录。恢复在修改目标前校验快照原始字节、摘要、应用身份、schema checksum 和内建 release；数据库与配置名称必须为新。恢复生成新所有权 lineage／epoch 和命令窗口，清除旧运行时观测并保留回执。无回执的旧窗口 ID 不能再次执行，保留回执仍需当前授权。

维护窗口必须停止全部写者；备份包无法证明另一台机器上的 Host 将来不会启动。此路径只支持单个主 SQLite 存储，不含外部源或密钥材料，不提供分布式恢复或外部副作用回滚。

## 验证与证据

```sh
GOTOOLCHAIN=local go test -race -count=1 ./...
GOTOOLCHAIN=local go vet ./...
npm run verify:f1 -- --go /path/to/go1.26.0/bin/go
```

`verify:f1` 默认保留一个新临时输出目录并打印路径，记录命令、日志、环境、源码摘要和结果；显式 `--out` 必须新建或为空。当前执行验收要求 Linux amd64，交叉构建单独报告。测试使用真实 SQLite、子进程和本地 socket，覆盖显式提交栅栏、JCS 向量、生命周期清理、旧计划、撤权、错误帧、响应丢失、恢复和 WAL 备份恢复。

[预算](../tests/f1/budgets.json) 在测量前声明：1 KiB 文本、并发 8、预热 10 条后测量 200 条，p95 ≤250 ms、p99 ≤1000 ms、吞吐 ≥20 条／秒、错误为 0，Host 峰值 RSS ≤256 MiB。这些是本地回归阈值，不是产品服务承诺；运行记录保留延迟分位数、吞吐、RSS 和正确性观测。固定运行限制包括 32 个调用、4 个 SQLite 连接、3 秒命令／busy 限额、1 MiB 帧及 JSON 深度 64。内部命令只接收命名只读查询和 owner 绑定领域写仓储；Host 保留实际查询依据并在同一提交事务内重验，含行 revision、不存在与集合谓词。每次调用最多 64 次查询，输入／结果各 ≤64 KiB，总依赖 ≤1 MiB，读取会话在计划结束时关闭。

Windows amd64 原生检查使用 `npm run verify:f1:windows`。Windows CI 会创建第二个普通账户验证跨账户 ACL 拒绝，并在结束后清理。手工原生运行需要 `FONS_WINDOWS_TEST_USERNAME` 和 `FONS_WINDOWS_TEST_PASSWORD`，指向单独准备的普通本机账户；缺少前置条件时记录 blocked。该入口独立于 Linux 性能验收，构建本身不能使 Windows 原生验收通过。

[验收映射](f1-acceptance.zh-CN.md) 区分已测范围、不可用平台和后续子系统用例。Windows 服务安装、ARM64、公共 SDK 兼容、插件／多源流程、在线升级、purge 和发行级长稳负载验证均不属于本次已验证交付。O02 发行许可仍未决。
