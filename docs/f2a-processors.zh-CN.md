# F2a 本地处理插件

[English](f2a-processors.md) | 简体中文

在 [Linux 和 Windows amd64](f2a-acceptance.zh-CN.md) 上，可通过可选构建让 `example.transform.put@1.0.0` 的业务模块调用单个处理器或按顺序执行多段处理。每个命令仍由业务模块将一次变更与回执写入同一个 SQLite 事务。[默认 F1 构建](f1-headless.zh-CN.md)使用内置 Go 处理器，不链接 Wasm 运行时，也不创建插件表、插件目录或后台调度器。

示例使用新库。F1 用实际可执行文件的摘要固定版本。首次正常运行 `start --processors` 会将第 1 版数据库原地升级至第 2 版，并将原绑定迁到第 0 位。第 2 版须用匹配的可选构建和 `--processors` 启动。现有部署请先阅读[协同备份、升级和回退](f2a-recovery.zh-CN.md)，先做完整快照，在新位置演练切换。

## 运行两个独立构建的处理器

在仓库根目录使用 Go 1.26.0 和 Python 3。Python 在 Host 外部构建示例制品。请使用全新的 `var/f2a-demo` 目录，在第一个终端保持 Host 前台运行。

```sh
mkdir -p bin var
mkdir -m 700 var/f2a-demo
GOTOOLCHAIN=local go build -tags fons_wasm -o bin/fons-wasm ./cmd/fons
bin/fons-wasm --config var/f2a-demo/app.json init --app-id demo --database sqlite --location app.sqlite
bin/fons-wasm --config var/f2a-demo/app.json start --processors
```

在第二个终端构建并安装两个示例。此处由可信的本机构建脚本生成安装请求，含绝对路径和固定的发布摘要。脚本使用 `-trimpath -buildvcs=false`，消除工作区路径与 Git 修订号对制品的影响。工具链或源码改变仍可能产生新摘要。已获批的字节保留原发布标识。使用外部制品时，需单独核实获批的摘要。管理套接字沿用本机部署身份校验。

```sh
run_fons_demo() {
  bin/fons-wasm --json --config var/f2a-demo/app.json "$@"
}
for step in trim wrap
do
  python3 scripts/build-processor.py "$step" "var/f2a-demo/$step" > "var/f2a-demo/$step.json"
  run_fons_demo plugin apply --input "var/f2a-demo/$step.json"
  python3 - "var/f2a-demo/$step.json" <<'PY' | run_fons_demo plugin apply --input -
import json, sys
p = json.load(open(sys.argv[1]))
print(json.dumps(dict(action="activate", operation_id="activate-" + p["plugin_id"],
                      plugin_id=p["plugin_id"], release=p["release"], expected_revision="1")))
PY
done
run_fons_demo plugin apply --input - <<'JSON'
{"operation_id":"bind-demo","action":"bind","mode":"pipeline","providers":["example.trim","example.wrap"],"expected_revision":"1"}
JSON
run_fons_demo plugin status
```

先去除首尾空格再加方括号，会得到 `[ab中]` 和修订号 `"1"`。调换顺序后，方括号内会保留空格。用相同 ID 和输入重试将读到原有回执。

```sh
printf '%s\n' '{"record_id":"A","expected_revision":"0","text":"  ab中  "}' > var/f2a-demo/input.json
run_fons_demo command new-id --command example.transform.put --contract-version 1.0.0 \
  --input var/f2a-demo/input.json > var/f2a-demo/id.json
operation=$(python3 -c 'import json; print(json.load(open("var/f2a-demo/id.json"))["result"]["operation_id"])')
run_fons_demo command invoke --command example.transform.put --contract-version 1.0.0 \
  --input var/f2a-demo/input.json --operation-id "$operation"
```

## 授予并撤销查询权限

插件清单可以声明所需的查询。首次安装后，插件保持禁用，配置和授权为空。启用选择、配置、授权和绑定各自从修订号 `"1"` 开始，独立递增。修改前从 `plugin status` 读取相应的十进制字符串。提交过期修订号会返回 `CONFLICT`。

继续在第二个终端操作。下例仅授权查询当前命令的目标记录。绑定后，查询插件读取 A 并附加新输入，得到 `[ab中]+` 和修订号 `"2"`。然后撤权、检查处理链的阻断状态，最后显式恢复内置处理器并停止 Host。

```sh
python3 scripts/build-processor.py lookup var/f2a-demo/lookup > var/f2a-demo/lookup.json
run_fons_demo plugin apply --input var/f2a-demo/lookup.json
run_fons_demo plugin apply --input - <<'JSON'
{"operation_id":"grant-a","action":"grant","plugin_id":"example.lookup","expected_revision":"1","grants":[{"query_id":"example.transform.get","contract_version":"1.0.0","scope_policy_id":"target","scope_params":{}}]}
JSON
python3 - <<'PY' | run_fons_demo plugin apply --input -
import json
p = json.load(open("var/f2a-demo/lookup.json"))
print(json.dumps(dict(action="activate", operation_id="activate-lookup",
                      plugin_id=p["plugin_id"], release=p["release"], expected_revision="1")))
PY
run_fons_demo plugin apply --input - <<'JSON'
{"operation_id":"bind-lookup","action":"bind","mode":"single","providers":["example.lookup"],"expected_revision":"2"}
JSON
printf '%s\n' '{"record_id":"A","expected_revision":"1","text":"+"}' > var/f2a-demo/update.json
run_fons_demo command new-id --command example.transform.put --contract-version 1.0.0 \
  --input var/f2a-demo/update.json > var/f2a-demo/update-id.json
update=$(python3 -c 'import json; print(json.load(open("var/f2a-demo/update-id.json"))["result"]["operation_id"])')
run_fons_demo command invoke --command example.transform.put --contract-version 1.0.0 \
  --input var/f2a-demo/update.json --operation-id "$update"
run_fons_demo plugin apply --input - <<'JSON'
{"operation_id":"revoke-a","action":"grant","plugin_id":"example.lookup","expected_revision":"2","grants":[]}
JSON
run_fons_demo plugin status
run_fons_demo plugin apply --input - <<'JSON'
{"operation_id":"restore-builtin","action":"bind","mode":"single","providers":["builtin.ascii"],"expected_revision":"3"}
JSON
run_fons_demo stop --timeout-ms 5000
```

撤权后，`plugin status` 返回 `ready=false`，`status` 显示 `processors_ready=false`。调用这条处理链的新命令会返回 `FORBIDDEN`，管理通道仍可用。插件被禁用、制品丢失或损坏时，处理链返回 `DEPENDENCY_BLOCKED`。Host 不会自动跳过任何一步。

| 动作 | 除 `action` 和 `operation_id` 外的字段 | 效果 |
| --- | --- | --- |
| `install` | `plugin_id`、绝对路径 `directory`、`release` | 登记不可变的本机制品，已有选择保持不变 |
| `activate` | `plugin_id`、`release`、`expected_revision` | 用当前授权与配置准备并选用该版本 |
| `upgrade` | `plugin_id`, `from_release`, `release`, `expected_revision` | 核对原摘要，准备新版本，记录切换前后两个摘要 |
| `rollback` | 同 `upgrade`，另加 `upgrade_operation_id` | 反向切换一次已成功的升级，按当前授权重新核验 |
| `disable` | `plugin_id`、`expected_revision` | 停止新调用并等待在途实例退出 |
| `configure` | `plugin_id`、`config`、`expected_revision` | 整体替换配置，如用 `{"value":"B"}` 固定查询 B |
| `grant` | `plugin_id`、`grants`、`expected_revision` | 整体替换查询授权，`[]` 表示撤权 |
| `bind` | `mode`、`providers`、`expected_revision` | 选择 `single` 或有序、非空、无重复的 `pipeline` |

同一个操作 ID 只能重放同一请求。响应丢失后，用 `operation get --operation-id ID` 核对。操作可能处于已登记、选择已持久化或已实际生效等阶段。操作失败时，即使查询本身成功，CLI 也会返回非零退出码。控制提交结果不明时，Host 会阻断准入，直到新 Host 按持久记录完成核对。用同一可执行文件执行 `start --processors --recovery` 可在不启动插件实例的情况下诊断、禁用、撤权或重新绑定内置处理器。停止后正常启动即可提供业务服务。

激活请求超时或响应丢失时，按[激活核对步骤](f2a-recovery.zh-CN.md#activation-recovery)检查原操作、当前选择和绑定，再决定是否继续。

## 调度与授权

- [业务模块](../examples/headless/processor.go)只把记录 ID 和十进制修订号投影到快照。每一步接收并返回仅含 `text` 字符串的对象，文本上限为 1,024 个 UTF-8 字节。可选配置 `value` 上限为 255 个 UTF-8 字节。仅末段可提出 `example.transform-plan/v1`，目标、修订号和最终文本必须完全匹配。写入由业务模块执行。
- 唯一的查询契约是 `example.transform.get@1.0.0`。`target` 搭配 `{}` 仅允许命令目标，`records` 搭配如 `{"record_ids":["A","B"]}` 的参数最多指定 32 个不同 ID。每次新读取都要同时满足清单声明、当前授权、业务规则和调用者策略。CLI 使用本机部署策略。测试通过注入受限调用者验证权限交集，无需增加用户目录。
- Host 独立记录实际读取的依赖，在提交前复核处理顺序、发布摘要、运行代次、修订号、调用者权限和依赖。即使改回原值，旧计划也会失效。插件计算不持有写事务或提交锁。已获准的事务可在撤权生效前结束。
- 本机制品包含 `plugin.json`、`integrity.json`、`processor.wasm` 和 `contracts/` 下登记的 Schema。发布标识由 `sha256:` 和完整性清单原始字节的摘要组成。登记前会将私有目录 `<数据库路径>.plugins` 中的文件和目录同步落盘。孤立制品占用 32 个发布名额之一，不会被自动发现并激活。当前没有在线垃圾回收或公共分发信任服务。

## 测试覆盖

| 范围 | 已验证的行为 |
| --- | --- |
| A03、A04 | [SQLite 和真实插件](../internal/plugin/manager_test.go)验证调用者和插件两个方向的越权都会被拒绝。即使插件已关闭句柄，只读依赖发生变化仍会阻止旧计划写入。 |
| A05 | [控制操作中断测试](../internal/plugin/transition_test.go)检查最后一个持久化步骤能否保留。另有测试分别在事务提交前和旧计划取得提交锁前暂停，验证撤权顺序。 |
| A06 | [真实 Go/WASI 契约测试](../internal/plugin/wasm/conformance_test.go)覆盖非法响应、非零退出、忽略权限拒绝、缓冲区边界、句柄生命周期、查询限额、超时和导入检查。[调度测试](../internal/plugin/wasm/runtime_test.go)覆盖队列满载、取消等待和名额回收。 |
| A07 | [发布测试](../internal/plugin/crash_test.go)分别在制品落盘、操作登记、发布记录提交后强制终止测试进程。[制品校验](../internal/plugin/artifact/artifact_test.go)覆盖固定摘要、元数据、额外文件、链接和篡改。 |
| A11 | [恢复测试](../tests/f2a/recovery.py)核对同一快照内的全部登记制品与命令回执。[升级和回退](f2a-recovery.zh-CN.md)使用新位置与固定的发布摘要。 |
| 集成 | [本机 Host 验证](../tests/f2a/native.py)用只读 SQLite 查询交叉核对 CLI/RPC 结果，覆盖并发修改绑定、模块状态变化、版本替换、恢复和回执重放。 |

## 默认构建的开销与延迟

[当前 amd64 报告](f2a-acceptance.zh-CN.md)包括恢复功能。以下数据用于回顾加入协同备份之前的改动。

[Linux amd64 交替对照](evidence/f2a/default-comparison-20261223.json)使用同一 Go 客户端，每条文本 1 KiB，并发 8。每个 Host 先预热 10 条，再计时 200 条。三种构建的六种执行顺序各跑两次，表中数据为每种构建 12 轮独立 Host 的中位数。全部运行零错误，记录与回执数量一致。

| 默认构建 | P95 | P99 | 吞吐（条/秒） | 峰值 RSS（KiB） |
| --- | ---: | ---: | ---: | ---: |
| 修复前 `cc58891` | 20.48 ms | 54.31 ms | 873 | 18,618 |
| 完成两项 F1 修复 `2a26528` | 9.98 ms | 12.39 ms | 1,337 | 18,700 |
| 引入 F2a 后不加构建标签 | 9.81 ms | 12.59 ms | 1,286 | 18,676 |

三种构建的依赖清单均为相同的 151 个包。相对 `2a26528`，加入可选构建路径后，默认精简二进制增加 12 KiB。根模块为带标签构建锁定了 wazero，默认构建不链接 wazero 或插件包。

[额外诊断](evidence/f2a/default-saturation-20261223.json)中，不加标签的 F2a 构建在并发 16 和 32 下各完成 4,096 个正式命令，全部成功。P99 中位数分别为 21.25 ms 和 64.62 ms。并发 32 时，原版本发生 116 次断连，该无标签构建单轮最高 P99 为 207.61 ms。共享机器的负载会波动，数据只用于本地回归。

## 协议兼容性

[processor/v1](processor-v1.zh-CN.md) 说明线协议及适用范围。运行任一 F2a 验证脚本前，请先在虚拟环境中用 `python3 -m pip install -r prototypes/f0/requirements.txt` 安装已有的测试依赖。Windows 使用 `python`。执行 `python3 -B tests/f2a/abi.py` 可独立于 Host 校验四个报文方向。两套原生验证还会构建独立 Go/WASI 插件，用同一批固定向量检查实际执行结果。

在任一验证脚本后加 `--budget-runs 3` 可重复测量三轮。每轮都按原负载启动三个新 Host，所有轮次均须通过。报告的 `performance` 保存首轮，`repeat_performance` 保存余下各轮。Windows 还分别记录命名管道连接、发送与等待响应的 p95 和最大耗时，三阶段共用三秒命令期限。压测客户端不会重试已提交的命令。

两套验证还会测量不经过 SQLite 和管理通道的[直接调用](../internal/plugin/wasm/cost_test.go)。`go1`、`go3`、`wasm1`、`wasm3` 各在独立测试进程运行，末尾数字表示处理段数。两种目标都编译同一份[业务函数](../internal/plugin/wasm/testdata/cost/work.go)。可用 `go test -tags fons_wasm,fons_cost -count=1 -v -run '^TestProcessorV1Costs$/^wasm3$' ./internal/plugin/wasm` 查看三段 Wasm 采样，完整组合与门槛由验证脚本核对。`fons_cost` 标签只用于测试。

## Windows 原生验收

Windows amd64 可选构建使用本地 NTFS，私有目录仅允许当前账号及 SYSTEM 访问，显式刷盘后在同卷禁止覆盖地发布目录。[原生工作流](../.github/workflows/f2a-processors.yml)为反向测试准备临时普通账号与第二个卷，使用 Go 1.26.0、Python 3.12 和 Node 24 运行默认验证与 `npm run verify:f2a:windows -- --out PATH`。平台不符或缺少夹具时会阻断。[原生报告](evidence/f2a/amd64-20261223/windows.json)记录了实测范围。进程中断测试无法证明物理断电下的行为。

Windows 处理器性能对照在启动前指定 `--runner-data`。F2a 和 F3 仅将计时 Host 的数据放在同一个独立的固定 NTFS 数据卷上。[配对诊断](../tests/f2a/volumes.py)在验收之外对两个卷复用两套负载。本机运行不加选项仍沿用原位置。参见[存储决策](notes/implemented/testing/2026-12-26-windows-writes.zh-CN.md)。

## 验证与边界

运行 `npm run verify:f2a -- --go /path/to/go --out /tmp/fons-f2a-evidence`，输出目录须新建或为空，环境须支持 Go 竞态检测。脚本执行 vet 和竞态测试、对比两种构建的依赖，随后用实际进程、WASI 命令和 SQLite 验证行为。独立 Python 客户端按[原 F1 负载和预算](../tests/f1/budgets.json)对照内置、单 Wasm、三个 Wasm 串联，冷激活单独计时。[Linux 报告](evidence/f2a/amd64-20261223/linux.json)记录测试数量、源码和日志摘要、制品摘要、分位延迟、吞吐、峰值 RSS 及持久数据计数。默认构建另用 `npm run verify:f1` 验证。

[资源上限](../tests/f2a/budgets.json)包括最多 8 个插件、全局并发 4、每个已准备的程序并发 2、等待队列 8 个名额。单次调用含排队最多 1.5 秒，每个新实例的线性内存上限为 32 MiB。一次调用最多尝试查询 8 次，同时持有 4 个句柄，累计响应不超过 64 KiB。[运行时](../internal/plugin/wasm/runtime.go)核验导入函数的准确签名。[查询接口](../internal/plugin/wasm/queries.go)提供 `query_open`、`query_len`、`query_read`、`query_close`。实例没有预开放目录、环境机密或网络监听端口。

确认停用后，若仍有其他程序已加载，可选 Host 最多保留一份空闲的[已编译代码](../internal/plugin/wasm/image.go)，占用原有 9 个程序槽位之一。重新启用时仍要加载并核对制品、选择和授权。只有发布摘要和模块摘要都相同才可复用代码。旧代际永久退出，每次调用仍创建新实例，使用独立的内存和句柄。执行中的程序按正常流程退出。编译其他程序或关闭最后一个程序时释放已保存的代码，不跨 Host 共享，也不写入磁盘。

Linux 运行器还会用原 Go 客户端对默认 Host 重复测量 7 轮，分位数与 Python 客户端的对照单独统计。[默认版回归记录](evidence/f2a/default-regression-20261223.json)和[源码摘要](evidence/f2a/sources-20261223.json)可用于核对上表的实测版本。[后续构建验证](evidence/f2a/pinned-linux-amd64-20261223.json)和[更新后的源码摘要](evidence/f2a/pinned-sources-20261223.json)覆盖了插件的可复现构建。上述早期测量均在加入协同恢复之前完成。当前的制品摘要、默认程序开销及旧版对照见 [amd64 验收结果](f2a-acceptance.zh-CN.md)。

已验证示例业务和本机可信安装相关的 [A03～A07、A11 与 A12](acceptance-spec.zh-CN.md) 子集。线协议冻结范围为这两个实测 amd64 目标。[完整设计](detailed-design/plugins.zh-CN.md)仍需完成 ARM64 验收、分发及多源联合恢复。当前范围不含远程身份、UI 插件、插件迁移、跨源写入或公共 SDK。
