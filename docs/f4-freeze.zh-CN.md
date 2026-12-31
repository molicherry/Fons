# Go SDK 冻结评审结论

[English](f4-freeze.md) | 简体中文

以下重建命令针对 `40d5627` 保留的评审输入。验证当前分支和历史包，请按 [F4.3 流程](f4-3.zh-CN.md)分别检出相应修订。

**2026-12-29，F4。** 本次工程评审批准冻结 `go/preview.2` 的精确 Go 源码契约。适用范围为[实测 amd64 系统](f4-support.zh-CN.md)上每个 Host 使用一个本机 SQLite 槽位的可信应用。**暂不批准公开 Go v1**。现有私有交付仍为预览版。协议常量、导入路径、数据库格式和驱动选择均未改变。

## 冻结范围

| 接口 | 本次核定的保证 | 需要重新评审的变更 |
| --- | --- | --- |
| `fons.dev/fons/sdk/go` | 编译清单 57 项。契约仅依赖标准库。保留错误字段、结果 JSON 标签、所有者回调类型及方法集。 | 字段、顺序、标签、可比较性、接口方法、常量值或 SDK 标识 |
| `fons.dev/fons/sdk/host` | 20 项。`Open` 接受 `go/preview.1` 和 `go/preview.2`。不支持的 SDK 在获取存储前失败。 | 注册、启动、清理、取消、信任或存储所有权语义 |
| `fons_web` | 新增 19 项。`OpenWeb` 需要 `go/preview.2`、一个已选定的回环槽位及匹配的激活修订号。监听和登录归应用负责。 | 修改公共导出、接受旧版调用方或静默启动 Web 资源 |
| 插件 | 维持 [processor/v1](processor-v1.zh-CN.md) 和 [Web SDK 1.0.0](web-v1.zh-CN.md) 的既有适用范围。 | 新的引擎、运行时制品、浏览器或平台组合 |

[编译清单](../tests/f4/go-preview.json)按声明、字段和包名计数。[策略](../tests/qualification/freeze.json)锁定 SHA-256 `46ffe40e0ac91d2aff8d6d56084f47063212c6c5b5b98f4d192d19b4d3e64bb2`。评审覆盖 Go 1.26.0 下的源码兼容性。原生动态库 ABI、内部包、直接读写控制表和通用多数据库 Host 均在范围外。

所有权、限期 SQL 能力和重试语义见[嵌入契约](go-preview.zh-CN.md)。可信适配器对每次调用认证。提交时和返回结果前再次授权，重放同样适用。必要工作任务失败时停止准入。关闭超时只结束本次等待，实际清理期间仍占有槽位。写入未决时，先重开原槽位核对原回执，再决定是否使用原身份重试。产品字节未改变的 [A03、A06、A08 和 E01～E08](acceptance-spec.zh-CN.md#external) 复用[原有证据](f3-preview.zh-CN.md#external-app)。

## 模块与程序身份

| Git 输入 | 归档字节 | 解压字节 | Go 模块校验和 |
| --- | ---: | ---: | --- |
| [`fea5bee` 私有精简包](evidence/f4/amd64-preview-20261229/linux.json) | 2,139,598 | 2,066,524 | `h1:emAzUfQ/0sM5sBLV4AZ1Qf+PxHrgRcdszYXWYRqlK1k=` |
| `fea5bee` 完整根模块 | 70,122,818 | 201,217,375 | `h1:2CqjYXRP1kL/4XR3SKasJV9zbfH+8aK8xyw4ej1IcF4=` |
| [`9b3845b`](https://github.com/molicherry/Fons/commit/9b3845b410348bfcbab241ab9efb6b8b04b43d00) 完整根模块 | 2,406,342 | 5,991,259 | `h1:GNLntCNgCOH/CLHtM7RxlgZGA4YfnxvSf9ygGLTp2vU=` |

前两份归档使用同一伪版本和 `go.mod`。互换两份依赖锁时，Go 校验和检查在两个方向都拒绝加载。旧版预览缓存必须隔离。保留原始归档用于回退，禁止修改已有校验和强行安装。Go 内容校验和与 ZIP 字节摘要各有用途。

[证据目录](evidence/go.mod)使用不含软件包的嵌套模块。旧树中 195,440,495 字节的历史记录和后续新增观测均不再进入普通客户端的下载。Git 中仍保留报告。新根模块采用 `v0.0.0-20261229033017-9b3845b41034`，产品源码与 `fea5bee` 相同。评审使用固定 Go 工具链自带的模块打包逻辑，核对符合要求的完整 Git 文件清单。归档变化须使用经过评审的新版本。

## 准入与回退

[九组预览配对](f4-compatibility.zh-CN.md)的结论仍适用于原导出。新完整模块另行构建了原始修订 1 和当前修订 4 客户端，禁用工作区及模块替换。两者均可在新槽位运行。每个原生环境通过 5 项无界面测试和 6 项带 Web 标签的测试。后者包含在获取存储前拒绝协议 1 调用方。此次未扩展浏览器适用范围。

两种完整模块重建的修订 4 均被原私有修订 4 的存储副本拒绝，即使传入精确旧摘要也无法替换。演练单独将应用修订号推进至 5，在副本上完成升级，无新增 DDL。程序重放一份旧回执、接受一次隔离写入、重启并拒绝旧程序。用原程序打开保留副本后仅有原来的一份回执。禁止在活动库原地降级，回退前须对账切流后的写入。此处交付的模板仍声明修订 4。

## 变更及弃用规则

当前已评审版本线保留协议 1 的无界面准入。新增接口也要比对原编译清单和精确客户端锁。接口增加必需方法、调整字段顺序或改变默认行为时须给出明确兼容性结论。破坏性变更应采用新协议，记录新旧调用顺序，提供迁移或适配方案，保留上一个已验收版本，并证明副作用前拒绝和可回退。升级不扩大授权。

公开 v1 前，维护者须确定模块来源、名称、分发权、支持周期及签名主体。对拟议稳定版，宣布弃用时同时给出替代接口、最后支持版本及移除边界。旧路径至少保留后续一个受支持版本，只在已评审的破坏性版本边界移除。紧急撤回须给出影响和恢复说明。实际拟发布版本、最终依赖锁、迁移与[生产发行控制](f4-production.zh-CN.md)必须重新验收。本评审不承诺稳定版支持日期。

## 复测

使用有完整历史的干净检出、Python 3.12、Git、Go 1.26.0 和 C 编译器。先用 `go mod download` 预热第三方缓存。Linux 还需 `findmnt` 和 `readelf`。Windows 使用 Python 和本地固定 NTFS 卷私有目录内的新路径。参见[原生工作流](../.github/workflows/f4-review.yml)。

```bash
set -euo pipefail
umask 077
trial=$(mktemp -d)
npm run verify:f4:api
npm run test:f4
npm run test:f4:review
python3 -B tests/qualification/native.py --out "$trial/native.json"
```

在实测 Debian 环境，将 `pin` 设为独立核准的[评审索引](f4-production.zh-CN.md)摘要，`pair` 设为原来含五个文件的私有目录。首条命令生成[源码复核包](f4-sdk-kit.zh-CN.md)。验证命令重建复核包并逐字节比较，再尝试干净构建。两条路径均使用本地依赖缓存验证模板。

```bash
python3 -B tests/qualification/kit.py --index-sha256 "$pin" --private "$pair" --out "$trial/sdk.zip"
python3 -B tests/qualification/kit.py --index-sha256 "$pin" --private "$pair" --verify "$trial/sdk.zip"
```

实测 `fons-9b3845b-go-review.zip` 为 2,712,746 字节，SHA-256 为 `4dcf737b55dcbd77c007f4528bc8aa9708a37c966732c35d76c2665139d53bf5`。该摘要覆盖整个私有复核包，包含模板和声明。解压收到的包之前，应通过独立可信渠道取得摘要进行核对。
