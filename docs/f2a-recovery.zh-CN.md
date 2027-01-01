# F2a 备份、升级与回退

[English](f2a-recovery.md) | 简体中文

按需要变更的对象选择操作。

| 目标 | 命令 | 效果 |
| --- | --- | --- |
| 切换一个运行中的处理器 | `plugin apply` 的 `upgrade` 或 `rollback` 动作 | 保留当前业务记录、授权、配置和绑定，增加选择修订号。 |
| 用同一可执行文件恢复 | `database restore` | 在新位置恢复备份时的数据、结构和二进制选择。 |
| 切换到带标签的可执行文件 | `database upgrade` | 以兼容的第 1 或第 2 版快照为输入，创建使用当前二进制的第 2 版副本。 |
| 回到升级前的恢复点 | `database rollback` | 创建匹配旧二进制与旧结构的副本。恢复点之后的写入和撤权不会带入。 |

在[原生验证脚本](f2a-processors.zh-CN.md#协议兼容性)中测试已经使用第 2 版数据库结构的旧部署时，追加 `--previous PATH --previous-pin sha256:HEX`，提供可信的旧版可选程序及独立确认的摘要。验证会在临时目录启动旧程序、生成真实回执，分别在两个新位置执行升级和回退，再在两份副本上核对旧回执和新写入。

[原生验收结果](f2a-acceptance.zh-CN.md)覆盖 Linux amd64 和 Windows Server 2022 amd64，包括真实旧版程序。另一次 [Linux 中断演练](evidence/f2a/amd64-20261223/publication-linux.json)记录了五个发布节点上可见的文件。

<a id="activation-recovery"></a>

## 激活超时或响应丢失

保留原 `plugin apply` 请求和 `operation_id`。下面是[双处理器示例](f2a-processors.zh-CN.md)中首次激活 `example.trim` 后的两条只读检查。其他部署请使用原程序、配置及操作编号。发生超时后，先暂停后续的绑定或切换。

```sh
op=activate-example.trim
query_rc=0
bin/fons-wasm --json --config var/f2a-demo/app.json operation get --operation-id "$op" || query_rc=$?
printf 'operation get exit code %s\n' "$query_rc"
bin/fons-wasm --json --config var/f2a-demo/app.json plugin status
```

先检查查询响应的 `ok`。查询成功也可能返回非零退出码，因为命令同时报告原操作的失败。核对 `result.operation_id`、`kind`、`expected_revision`、`state`、`step` 和 `effective`。再从 `plugin status` 查看 `plugins` 中的选择修订号和发布摘要、`observations` 中的实际状态及 `binding.providers` 的顺序。激活和绑定是两次独立操作。

| 观察结果 | 接着做什么 |
| --- | --- |
| `succeeded`，`effective=true` | 按已完成处理。核对当前选择和就绪状态。后来可能已有其他变更。 |
| `failed / desired-not-applied`，`effective=false` | 同编号重放原请求会返回相同终态，改请求会发生冲突。确认旧选择和绑定仍有效，排除超时原因后，如仍需激活，用当前选择修订号和新操作编号提交。 |
| 仍在暂存、显示 `desired-committed`、查询失败，或状态与选择不一致 | 保留原编号和制品，等待进行中的操作结束再查。若 `needs_restart=true`，用原程序和配置重启 Host，让它按持久记录核对。重新查询操作和插件状态后再决定能否继续。 |

首次编译和例行业务调用有不同的耗时。仅收到 `DEADLINE_EXCEEDED` 或连接断开，无法判断新选择是否已提交。若重启后仍不能提供服务，请按[处理器恢复模式](f2a-processors.zh-CN.md)排查。保留原库供核对。

## 在线切换单个处理器

按[双处理器示例](f2a-processors.zh-CN.md)完成安装和激活，保持 Host 运行。先读 `plugin status`。以下命令假设原 wrap 已启用，选择修订号为 `"2"`。两个制品可以有相同的版本号。

```sh
python3 scripts/build-processor.py lower var/f2a-demo/v2 --id example.wrap > var/f2a-demo/v2.json
run_fons_demo plugin apply --input var/f2a-demo/v2.json
l1=$(python3 -c 'import json; print(json.load(open("var/f2a-demo/wrap.json"))["release"])')
l2=$(python3 -c 'import json; print(json.load(open("var/f2a-demo/v2.json"))["release"])')
run_fons_demo plugin apply --input - <<JSON
{"action":"upgrade","operation_id":"up-wrap","plugin_id":"example.wrap","from_release":"$l1","release":"$l2","expected_revision":"2"}
JSON
run_fons_demo plugin apply --input - <<JSON
{"action":"rollback","operation_id":"back-wrap","plugin_id":"example.wrap","from_release":"$l2","release":"$l1","expected_revision":"3","upgrade_operation_id":"up-wrap"}
JSON
```

升级时旧制品必须仍可读取。Host 在提交锁外用当前配置和授权准备目标版本。回退必须提供同一插件一次成功升级的操作 ID，且两个摘要须与当时的切换方向相反。修订号过期、制品丢失、代码无效、配置不兼容或缺少授权都会阻止切换。相同操作 ID 与相同内容重放会返回原操作结果。结果不明确时用 `operation get` 查询，由重启完成核对。没有隐式回退。切换后即使再切回原制品，旧计划仍不能提交。

## 离线复制完整恢复点

停止前台 Host 并等待进程退出，同时停止所有会修改该库或制品树的程序，包括绕过 Host 锁的工具。使用私有本机目录。保留实际可执行文件，另行可信地保存清单摘要。备份包含业务数据和授权状态。摘要只能核对完整性，无法认证发布者身份。

如需用相同二进制恢复示例，请选择以下流程。输出目录须新建或为空。目标配置、数据库、SQLite 辅助文件与制品目录均须未被使用。

```sh
run_fons_demo database backup --out var/demo-copy --operation-id demo-copy > var/demo-copy.json
pin=$(python3 -c 'import json; print(json.load(open("var/demo-copy.json"))["result"]["manifest_pin"])')
bin/fons-wasm --json --config var/copy/app.json database restore \
  --bundle var/demo-copy --location app.sqlite --manifest-pin "$pin"
```

可选构建识别第 1 版数据库原有的 `fons-backup/v1`，对第 2 版输出 `fons-backup/v2`。两者都是本机单库格式。[多源通用设计](contracts/backup-v1.schema.json)单独维护。v2 备份只含以下内容。

- `database.sqlite` 包含 WAL 中已提交的数据、迁移记录、持久选择、配置、授权、操作、业务记录与回执。数据库上限为 64 MiB。
- `artifacts/<digest>/` 包含所有已登记版本，覆盖已停用和保留的历史制品。没有制品时也保留空的根目录。路径仅取 64 位小写十六进制摘要。最多 32 个发布，每份遵守[处理器上限](../tests/f2a/budgets.json)。不复制运行目录中的孤立或暂存文件。
- `manifest.json` 最后发布。清单固定可执行文件、各项迁移校验和、数据库原始 SHA-256 和 `processors` 索引。索引记录原所有权信息、绑定修订号、业务记录数、回执数、未决操作数和排序后的制品摘要。每个发布摘要覆盖完整性清单原始字节，并通过它覆盖全部成员文件。`required_by` 的取值为 `enabled`、`disabled` 或 `retained`。

缺件、多件、链接、摘要不符、绑定无效、结构不匹配或出现未知字段都会使预检失败。恢复在私有位置暂存数据库，生成新的所有权谱系、Host 任期和重试窗口，保留数据集身份和持久操作证据，清除旧运行观测。依次发布已验证的制品树、SQLite 和配置，每步都禁止覆盖。多文件发布可能中断。缺少清单的备份不完整。失败或返回 `COMMIT_UNKNOWN` 时应检查现存文件，保留现场，换新位置重试。不要覆盖残留的恢复目录。

### 检查中断现场

| 可见状态 | 处理方式 |
| --- | --- |
| 备份目录已有数据库或制品，但没有 `manifest.json` | 该目录不能用于恢复。换空位置重新备份。 |
| 恢复目标只有制品树，或已有制品树和数据库但没有配置 | 保持目标停机，使用同一可信恢复点换新路径重试。 |
| 全部文件已存在，但 CLI 未收到确认 | 让原 Host 继续停机。核对摘要、身份、绑定和已有回执后再选择副本。确认丢失时，发布可能已经成功。 |
| 未决操作阻止升级 | 用匹配的程序在原部署完成核对，停机后重新备份并固定新摘要。保留原恢复点。 |

## 离线切换 Host 版本

`bin/fons-wasm-next` 应采用不同的可选构建。演练用去除调试信息和本机路径的构建生成不同的第二份程序。生产升级应使用已审核的目标程序。重新生成的字节完全相同则摘要不变，第 2 版数据库升级到自身会返回 `CONFLICT`。新工具可为缺少协同备份功能的旧部署创建快照。`--from-release` 必须与库中选择相同。省略该参数时，备份只接受当前可执行文件。Windows 可用 `Get-FileHash -Algorithm SHA256` 取摘要，转换为小写十六进制并加上 `sha256:`，传给相同的 CLI 参数。

```sh
old="sha256:$(sha256sum bin/fons-wasm | cut -d' ' -f1)"
tool=bin/fons-wasm-next
GOTOOLCHAIN=local go build -tags fons_wasm -trimpath -buildvcs=false -ldflags='-s -w' -o "$tool" ./cmd/fons
"$tool" --json --config var/f2a-demo/app.json database backup \
  --from-release "$old" --out var/checkpoint --operation-id before-upgrade \
  > var/capture.json
pin=$(python3 -c 'import json; print(json.load(open("var/capture.json"))["result"]["manifest_pin"])')
"$tool" --json --config var/new/app.json database upgrade \
  --bundle var/checkpoint --location app.sqlite --from-release "$old" --manifest-pin "$pin"
"$tool" --json --config var/previous/app.json database rollback \
  --bundle var/checkpoint --location app.sqlite --to-release "$old" --manifest-pin "$pin"
```

两个操作都要求可信的 `--manifest-pin`。升级会核验已登记制品，编译启用的代码但不运行插件，拒绝未决操作，在私有副本上执行正常迁移。可执行文件变化时增加模块修订号。回退保留备份中的版本选择，不做逆向 DDL，也不合并此后的更改。

**只启动一份副本。** 先核对报告中的 `builtin_release`、`framework_schema`、`storage_identity`、新的 `host_epoch`、`artifacts` 和 `pending_operations`。业务开放前要复核恢复点之后发生的撤权，处理状态差异。第 2 版可用匹配的二进制执行 `start --processors --recovery` 只开管理通道，检查完停机，再用 `--processors` 正常启动。第 1 版使用原 F1 二进制且不加此选项。核对绑定顺序、运行状态、业务事实和保留回执。旧重试窗口中未使用的 ID 无法产生新效果，查询已有回执仍需满足当前授权。隔离副本无法阻止独立运行的原库继续写入。

[Host 测试](../tests/f2a/recovery.py)、[快照测试](../internal/app/processors_backup_test.go)和[切换测试](../internal/plugin/switch_test.go)覆盖 A05、A07、A11 的这一子集。范围不含多源恢复、外部副作用、密钥托管、在线清理及运行库原地降级。
