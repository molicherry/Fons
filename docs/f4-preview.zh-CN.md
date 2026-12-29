# Go 预览版本地交付

[English](f4-preview.md) | 简体中文

Linux amd64 和 Windows Server 2022 amd64 的 `go/preview.2` 私有包已在 [F3 产品版本](f3-preview.zh-CN.md)上通过原生检查。用[双平台发行复核](f4-release.zh-CN.md)检查或重建精确的 ZIP。[SDK 评审](f4-compatibility.zh-CN.md)记录了旧版调用方及预览范围。本次不含公共源、正式签名、标签或分发许可。

## 核对公开 API

在本地准备 Go 1.26.0 与锁定模块，从仓库根目录运行。

```sh
npm run verify:f4:api
go test -count=1 ./tests/f4/api
```

[检查程序](../tests/f4/api/main.go)从编译器读取 `sdk/go` 和 `sdk/host` 的导出信息，先验证默认构建，再验证 `fons_web`。[清单](../tests/f4/go-preview.json)记录包名、符号名、常量、签名、字段顺序、标签、结构体可比较性和 Web 增量，并保留参数名供审查。用 `go run ./tests/f4/api -print` 打印候选清单。接受更新前须结合 SDK 版本、迁移策略与外部构建审查差异。仅凭此项无法证明源码或行为兼容。原生套件在 Linux amd64 和 Windows Server 2022 amd64 各检查一次。

## 复现原始 Linux 演练

本段 Linux 专用命令在 `fea5bee` 干净检出内执行，使用完整历史、Python 3.12、已锁定的校验器及 [F3](f3-acceptance.zh-CN.md#application-run) 所用 Linux Go 下载缓存。按[声明核查流程](third-party.zh-CN.md)准备锁定模块和 Web 构建。将 `evidence` 设为同一源码版本对应的双系统 F3 证据目录绝对路径。目录须含两平台的 API 结果和独立应用测量。较早的 `68dabfc` 归档仅提供对照，不能作为本次候选输入。

```bash
set -eu
umask 077
trial=$(mktemp -d)
npm run verify:f4 -- --evidence "$evidence" --out "$trial/rehearsal"
```

[构建程序](../scripts/verify-f4.py)复核已有 A、E 报告，并把两种 Go 接口配置分别与 `68dabfc` 比较。重新生成经过审阅的声明，利用 E01 文件代理生成独立模板。两个独立目录须得到字节一致的 ZIP。随后在全新模块缓存与构建缓存中复现无界面和 Web 两个实测程序，核对导入与模块校验和，且不能改动模板锁文件。包内笔记应用升级由归档修订 3 程序创建的隔离副本，重放旧批次并写入一条新记录。重建程序须重开槽位，取出旧回执并读到全部三条记录。保留的数据库须与原件逐字节一致。E08 提供配套旧版程序的摘要、迁移与回退观测。

输出为 `candidate.zip` 和 `report.json`，应保存在私有目录。通过独立于包的可信渠道取得预期 SHA-256，将 `pin` 设为 64 个字符的摘要。[检查程序](../tests/f4/delivery.py)仅需 Python 标准库，不执行包内程序。只读检查时省略 `--extract`。

```bash
python3 -B tests/f4/delivery.py "$trial/rehearsal/candidate.zip" \
  --sha256 "$pin" --extract "$trial/unpacked"
```

离线使用与回退步骤见[包内指南](f4-guide.zh-CN.md)。模板不含 `replace`。稀疏 SDK 导出与实测提交使用同一伪版本，必须保留在独立缓存中。第三方下载另行准备。包内含默认 CLI、无界面笔记应用、双语指南、SDK 代理、模板、API 清单、声明和清单文件。可选 Web 程序只在复核时重建。

## 适用范围和待决事项

| 目标 | 使用的证据 | 待办 |
| --- | --- | --- |
| Linux amd64 | F3 原生检查、两种 API 配置、候选包重建与程序交接 | 部署系统版本范围、物理设备故障 |
| Windows Server 2022 amd64 | 两次原生打包、离线应用、CLI 与 PowerShell、两种 SDK 探测、三次选择中断及回退 | 其他 Windows 版本与部署环境 |
| Linux 和 Windows ARM64 | 暂缓 | 原生验收与打包 |
| 公开交付 | 仅本地复核 | 发行许可、命名、来源证明、签名与吊销、正式支持矩阵 |

## Linux 实测

使用包含 [F3 结果](f3-preview.zh-CN.md)的检出读取证据，在 [`fea5bee`](https://github.com/molicherry/Fons/commit/fea5beefe74e776785cc2a55e5d4ebfd50d0ceec) 的干净工作树中构建。两目录须分开。将 `evidence` 设为结果检出中的 `docs/evidence/f3/amd64-preview-20261227` 绝对路径。在构建目录准备好锁定的 Web 制品，再执行前面的暂存命令。

编译器检查在[预览 API 清单](../tests/f4/go-preview.json)中记录 57 条 Go 契约、20 条装配接口及 19 条 Web 增量信息。两个 amd64 平台均匹配。两次 Linux 构建产生相同的 18,171,829 字节 ZIP，包含 41 份不同的声明正文。在含空格的路径中实跑了两个语言版本的[指南](f4-guide.zh-CN.md)。重建的无界面和 Web 程序均匹配 [E01 摘要](evidence/f3/amd64-preview-20261227/linux/application.json)。

包内程序升级了已部署修订 3 程序创建的副本。旧批次的两条记录准确重放，随后提交一条新记录。用模板重建的程序重开并核对三条记录和两份回执。保留的旧副本未改变。中断升级、不兼容拒绝与回退复用 [E08 实测](f3-preview.zh-CN.md#external-app)。本地 ZIP 与报告均保存在仓库之外。

| 输入 | 已核对的值 |
| --- | --- |
| SDK 版本 | `v0.0.0-20261227180419-fea5beefe74e` |
| SDK ZIP SHA-256 | `aa6a7d096dacb2490302341a5f1c89829df8b8291c9856319d10cdb5102e4632` |
| API SHA-256 | `46ffe40e0ac91d2aff8d6d56084f47063212c6c5b5b98f4d192d19b4d3e64bb2` |
| 证据索引 SHA-256 | `662dcd39305ef5c835f9dd429e119f18a3c5032b0178a1f80884671e5b3676dc` |

## Windows 交付演练

[任务 52425149411](https://github.com/molicherry/Fons/actions/runs/52425149411) 在 Windows Server 2022 上通过。两次原生打包与独立交叉构建得到相同的 17,825,859 字节。Windows 默认 CLI 保持 168 个包、7,785,472 字节。两种应用构建各通过四项独立测试。参见[原生记录](evidence/f4/amd64-preview-20261229/windows.json)和[首次工作目录错误](notes/implemented/feature/2026-12-29-windows-delivery.zh-CN.md#first-native-run)。

使用独立且拥有完整历史的干净工具检出目录。[Windows 构建器](../scripts/verify-f4-windows.py)要求产品输入与 `fea5bee` 一致，使用精确的[双平台证据索引](evidence/f3/amd64-preview-20261227/index.json)、Go 1.26.0、Python 3.12 和 Node 24。先运行 `go mod download` 和 `npm ci --prefix web --ignore-scripts --no-audit --no-fund`。只有准备步骤需要访问依赖仓库。输出父目录应为仓库外的可信私有目录。

在 Windows Server 2022 amd64 上使用 PowerShell 7.4 或更高版本。原生检查运行包内程序和[双语指南](f4-windows-guide.zh-CN.md)共用的命令。目标目录必须尚不存在。工作流将包留在临时 runner 内，仅上传成功验收报告。

```powershell
python -B scripts/verify-f4-windows.py --out "$env:TEMP\f4-windows"
```

在 Linux amd64 上按相同前置条件复现 Windows 包。将归档 SHA-256、大小、程序矩阵及发行元数据与独立 Windows 报告比对。交叉构建不会运行 Windows 二进制。解包前应从独立渠道取得可信摘要。

```bash
trial=$(mktemp -d)
python3 -B scripts/verify-f4-windows.py --cross --out "$trial/windows"
python3 -B tests/f4/delivery.py "$trial/windows/candidate.zip" --target windows/amd64 \
  --sha256 "$pin" --extract "$trial/install"
```
