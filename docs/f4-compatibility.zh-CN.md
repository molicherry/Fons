# Go 预览版 SDK 兼容性评审

[English](f4-compatibility.md) | 简体中文

`fea5bee` 在 Go 1.26.0 下通过了 [Linux amd64](evidence/f4/amd64-preview-20261229/linux-sdk.json) 和 [Windows Server 2022 amd64](evidence/f4/amd64-preview-20261229/windows-sdk.json) 检查。列出的组合可用于[私有发行演练](f4-release.zh-CN.md)。Go 公开接口仍处预览期。[机器策略](../tests/f4/sdk-policy.json)保持公开冻结和发布关闭。

后续[冻结评审](f4-freeze.zh-CN.md)锁定公共源码接口并核对 `9b3845b` 的完整 Go 模块。本页保留早期私有导出的结果。

## 版本差异

[兼容性检查](../tests/f4/compatibility.py)通过三个独立 Go 模块读取编译器导出。公开包为 `fons.dev/fons/sdk/go` 和 `fons.dev/fons/sdk/host`，前者只依赖标准库。应用负责自己的表、认证适配器、资源生命周期和迁移。[嵌入指南](go-preview.zh-CN.md)说明必要的回调与故障恢复。

| SDK 源码 | 协议 | 编译结果 |
| --- | --- | --- |
| `4eb3179` | `go/preview.1` | 57 条契约、20 条装配接口 |
| `68dabfc` | `go/preview.2` | 只有 `fons.SDK` 常量变化。原有 20 条装配接口保持一致，启用 `fons_web` 后新增 19 条 |
| `fea5bee` | `go/preview.2` | 两种 API 清单均与此前第二代预览逐字节相同。SDK 归档与应用程序摘要已变更 |

清单条目可表示包名、类型、字段、方法、函数或常量。检查覆盖字段顺序、嵌入、标签、可比较性和参数名。后续变动均需评审。接口相同无法单独证明属主 SQL、准入、取消或回执正确。按[发行索引](evidence/f4/amd64-preview-20261229/index.json)关联 [E01～E08 证据](f3-preview.zh-CN.md#external-app)、原 A 用例引用及新增的原生观察。

## 实测应用组合

两位编号的首位是笔记应用修订号，次位为 SDK 预览代次。表中的第二代使用 `fea5bee`。`3p` 保留 `68dabfc` 的应用及 SDK 导出。九种组合都使用移除开发替换后的[独立客户端](../examples/notebook/go.mod)和精确依赖锁。全部无界面程序编译成功。

| 组合 | 实测行为 |
| --- | --- |
| `11` | 第 1 版初始化原存储，能重开自己的保留副本 |
| `12` | 旧应用源码使用 SDK 2 构建、写入并重开 |
| `21`、`31`、`41` | 三个要求协议 2 的调用方在 SDK 1 上均返回 `UNSUPPORTED_VERSION`，未创建存储 |
| `22` | 第 2 版在 `11` 副本上追加属主迁移 |
| `3p` | 第 3 版升级 `22` 副本并删除冗余索引 |
| `32` | 使用候选 SDK 重建第 3 版后可初始化新存储并重启。不能以相同修订号替换已选中的 `3p` 程序 |
| `42` | 包内第 4 版在 `3p` 副本上推进选择，无新增 DDL。可选 Web 版本也能重建 |

`41` 的 Web 构建明确因缺少 `host.WebOptions` 和 `host.OpenWeb` 而失败。网络错误或工具链缺失均不计为该项通过。旧 Windows 诊断还通过本地替换构建了第 3 版。[原生交接](evidence/f4/amd64-preview-20261229/windows.json)单独核对了该程序。始终按可执行文件摘要选择，原程序、数据及适用的 Web 资源必须配套保留。

## 复现检查

在干净、具有完整历史的检出目录中准备 Python 3.12、Go 1.26.0 以及 `go mod download` 预热的可信锁定依赖。在仓库根目录执行。Windows 将 `python3` 换成 `python`，为 `--out` 指定私有目录内尚不存在的文件。Python 命令也会按默认和 Web 标签运行编译器检查及 Host 测试，需要 Git 历史和固定的 F3 证据。开发时可单独运行编译器对比。

```bash
npm run verify:f4:api
npm run test:f4
trial=$(mktemp -d)
python3 -B scripts/verify-f4-sdk.py --out "$trial/sdk.json"
```

## 更新锁之前

1. 对比 `go run ./tests/f4/api -print` 和[已评审清单](../tests/f4/go-preview.json)。接口增加方法时检查调用方提供的实现。核对结构体字面量、缺省语义、JSON 标签、常量、取消、权限、超时和重试行为。新增可选 API 必须保持旧客户端可使用原有公共包。

2. 保留旧 SDK 与可执行文件摘要。破坏性变更需明确新版本、适配或迁移步骤，并测试在产生副作用前拒绝不兼容输入。批准替换清单前，按受影响输入重跑独立客户端、升级回退及原生测试，保留原始历史证据。

3. 分别检查 [processor/v1](processor-v1.zh-CN.md) 与 [Web v1](web-v1.zh-CN.md)。已验收的 A06 记录在两个平台使用同一客体摘要，各接受 18 份、拒绝 15 份文档。A08 匹配三个锁定的 Web 制品和四个 SDK 用例。上述范围不延伸至新引擎、浏览器、公开客体打包或 ARM64。

4. 在公开冻结前确定正式模块路径、命名、许可、工具链与系统支持范围、弃用周期、支持的升级路径和发行信任机制。按这些条件与新校验和测试实际可发布的 Go 模块。文件代理中的精简导出必须与普通模块缓存隔离。根项目构建可能在 Go 的 `.info` 文件中记录检出目录自身的 Git 修订。若共享缓存内出现精简模块归档、已展开的模块目录或私有模块锁，则视为失败。
