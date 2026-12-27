# Go 预览版本地交付

[English](f4-preview.md) | 简体中文

F4 先在 Linux amd64 对 `go/preview.2` 开展离线演练。输入包括复核通过的 F3 修订、[独立笔记应用](go-preview.zh-CN.md)与[第三方清单](third-party.zh-CN.md)。本地构建不代表公开发行。本流程不包含 SDK 标签、公共源、签名与分发许可。

## 核对公开 API

在本地准备 Go 1.26.0 与锁定模块，从仓库根目录运行。

```sh
npm run verify:f4:api
go test -count=1 ./tests/f4/api
```

[检查程序](../tests/f4/api/main.go)从编译器读取 `sdk/go` 和 `sdk/host` 的导出信息，先验证默认构建，再验证 `fons_web`。[清单](../tests/f4/go-preview.json)记录包名、符号名、常量、签名、字段顺序、标签、结构体可比较性和 Web 增量，并保留参数名供审查。用 `go run ./tests/f4/api -print` 打印候选清单。接受更新前须结合 SDK 版本、迁移策略与外部构建审查差异。仅凭此项无法证明源码或行为兼容。原生套件在 Linux amd64 和 Windows Server 2022 amd64 各检查一次。

## 暂存与复核

使用干净检出和完整历史、Python 3.12、已锁定的校验器及 [F3](f3-acceptance.zh-CN.md#application-run) 所用 Linux Go 下载缓存。按[声明核查流程](third-party.zh-CN.md)准备锁定模块和 Web 构建。将 `evidence` 设为同一源码版本对应的双系统 F3 证据目录绝对路径。目录须含两平台的 API 结果和独立应用测量。较早的 `68dabfc` 归档仅提供对照，不能作为本次候选输入。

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
| Windows Server 2022 amd64 | 工作区与处理器原生用例、两种 API 配置、独立构建、SDK 及应用冒烟 | 候选包暂存、完整应用升级矩阵、其他 Windows 版本 |
| Linux 和 Windows ARM64 | 暂缓 | 原生验收与打包 |
| 公开交付 | 仅本地复核 | 发行许可、命名、来源证明、签名与吊销、正式支持矩阵 |
