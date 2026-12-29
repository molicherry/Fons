# amd64 私有发行演练

[English](f4-release.md) | 简体中文

[已复核的两个包](evidence/f4/amd64-preview-20261229/index.json)分别包含默认 CLI、独立无界面笔记应用、私有 Go 模块代理、锁定依赖的起始项目、双语指南、编译导出清单和依赖原始声明。另行重建可选 Web 程序用于比对。两个 ZIP 都不含 Web 服务、数据库、凭据、安装器或私钥。此次未向 GitHub 发布二进制包。

后续模块复核、最低系统和审批条件见[冻结评审](f4-freeze.zh-CN.md)、[支持矩阵](f4-support.zh-CN.md)和[生产发行规范](f4-production.zh-CN.md)。原交付包保持不变。

## 已核验输入

产品源码 [`fea5bee`](https://github.com/molicherry/Fons/commit/fea5beefe74e776785cc2a55e5d4ebfd50d0ceec) 保持为原 [F3 候选](f3-preview.zh-CN.md)。打包与 [SDK 评审](f4-compatibility.zh-CN.md)使用 [`49f4d43`](https://github.com/molicherry/Fons/commit/49f4d43909c19fba5185bea4f8a20e606e75291c)。发行复核工具引入于 [`98d6432`](https://github.com/molicherry/Fons/commit/98d6432968967c581a75fecbf79269f94dab745e)。区分这三个版本，使登记证据时程序、数据升级路径和 SDK 导出保持不变。

| 归档 | 字节 | SHA-256 |
| --- | ---: | --- |
| `fons-fea5bee-linux-amd64.zip` | 18,171,829 | `c2ad311c5fc1c03e21d41c9a660fb90ca14e2a3e81decd0286a544d98167d58e` |
| `fons-fea5bee-windows-amd64.zip` | 17,825,859 | `4dfd66133fca3755252f676cd8b6ba674974efc2cd387420508e9ca2c226e33d` |

[Windows 任务 52425149411](https://github.com/molicherry/Fons/actions/runs/52425149411) 在 Server 2022 内部版本 20348 执行。[原生报告](evidence/f4/amd64-preview-20261229/windows.json)与 [Linux 复现](evidence/f4/amd64-preview-20261229/windows-cross.json)的包长度、摘要、清单、九组应用与 SDK 组合及另一份早期 Windows 程序相同。工作流仅上传 `report.json` 与 `sdk.json`。GitHub 制品摘要覆盖封装两份报告的 Actions ZIP，和私有交付包摘要不同。

[Linux 报告](evidence/f4/amd64-preview-20261229/linux.json)也已逐字节复现。两个平台均保持 F3 默认 CLI 的摘要、体积和依赖图。独立缓存重建了无界面和 Web 两种配置。Windows 在两种配置下各运行四项应用测试，并执行 PowerShell 指南。再次开展原生验收请参考[构建流程](f4-preview.zh-CN.md)。

## 复核、重建与暂存

使用 Linux amd64 上具有完整历史的可信干净检出、Python 3.12 和独立可信的 F4 索引摘要。本轮实测为 `397d8c13b0faa5acf5479331c29442b1663ccc4f0b8e6b01ad91bcddfa7dfb8c`。请通过独立渠道确认，将值赋给下文的 `index_pin`。随不可信文件一同收到的摘要无法验证来源。只复核报告不需要 Go、npm 或运行中的数据库。

```bash
set -eu
umask 077
trial=$(mktemp -d)
python3 -B scripts/review-f4.py --index-sha256 "$index_pin"
```

[复核工具](../scripts/review-f4.py)检查五份报告的哈希、实测 F3 输入、Windows 原生任务与尝试次数、独立交叉构建、两份 SDK 探测结果、旧程序交接、升级和回退。若仍有原始 Actions ZIP，可加 `--artifact <路径>` 核对平台摘要与两份原始报告。首次采集时核对在线任务状态，制品到期后离线索引保留当时的标识与摘要。

**已有私有 ZIP 时**，将 `linux_zip` 和 `windows_zip` 设为两个可信路径。省略 `--stage` 可只做校验。

```bash
python3 -B scripts/review-f4.py --index-sha256 "$index_pin" \
  --linux "$linux_zip" --windows "$windows_zip" --stage "$trial/release"
```

**需要从源码恢复两份 ZIP 时**，选择全新目标。准备 Go 1.26.0、Node 24，运行 `go mod download` 与 `npm ci --prefix web --ignore-scripts --no-audit --no-fund`。断网环境可提供可信 Go 下载缓存和已预热锁定版本的可写 npm 缓存副本，执行 `npm ci` 时增加 `--offline`。Web 依赖用于收集原始声明。重建过程离线执行，要求 ZIP 摘要与原始记录一致，不产生新的 Windows 执行结果。

```bash
python3 -B scripts/review-f4.py --index-sha256 "$index_pin" --rebuild --stage "$trial/release"
```

**使用任一路径后**，复核已完成的目录，按需解包。将 `win_pin` 设为单独核对的 Windows 包摘要。[可移植检查器](../tests/f4/delivery.py)只需 Python 标准库，不执行 ZIP 内程序。

```bash
python3 -B scripts/review-f4.py --index-sha256 "$index_pin" --verify "$trial/release"
(cd "$trial/release" && sha256sum --check SHA256SUMS)
python3 -B tests/f4/delivery.py "$trial/release/fons-fea5bee-windows-amd64.zip" \
  --target windows/amd64 --sha256 "$win_pin" --extract "$trial/windows app"
```

先写入并重读两个 ZIP、`release.json` 和 `SHA256SUMS`，最后才写 `READY`。标志文件记录规范化发行清单的 SHA-256，本轮为 `78fe894abf52415492fef8fd230a2d1452328bde906291f7c943fa2e1acca006`。即使标志存在也需复核完整目录。失败时保留上一发行副本，隔离未完成目录，在新目录重试。不可手工补写标志。

## 在 Windows 上直接核验

接收方在 Windows 上独立取得可信检查工具。进入源码检出目录后使用 PowerShell。将 `$zip` 设为私有 Windows 包完整路径，`$winPin` 设为从独立渠道核实的摘要。选择路径较短的私有父目录。示例遇到已有目标会拒绝覆盖。

```powershell
$dest = Join-Path $env:TEMP 'fons preview'
python -B .\tests\f4\delivery.py "$zip" --target windows/amd64 --sha256 "$winPin" --extract "$dest"
if ($LASTEXITCODE -ne 0) { throw 'Package rejected' }
Set-Location -LiteralPath $dest
```

## 切换与恢复

遵循 [Windows](f4-windows-guide.zh-CN.md) 或 [Linux](f4-guide.zh-CN.md) 指南。停止写入方，保留精确旧程序与一致备份，在隔离副本上演练。笔记应用按 1 → 2 → 3 → 4 推进。Windows 检查逐级中断并继续选择，再逆序验证各级保留副本。过期程序、错误摘要、同修订号替换与跳版本均须失败。切换前验证原回执、授权、新写入和正常重启。回退前另行核对此后已接受的写入。涉及多数据源或 Wasm 制品的工作区应使用对应的[协同恢复](f3-recovery.zh-CN.md)。

## 来源核验及发行限制

此次私有演练未使用正式签名。若可信操作方提供针对 `release.json` 精确字节的独立 OpenSSH 签名、允许签名人文件和最新吊销列表，在发行目录外核验。身份为 `fons-preview`，命名空间为 `fons-private-preview-v1`。三份文件须一并提供。全部省略时只做摘要等检查。签名人策略与吊销信息必须来自独立可信渠道。

```bash
python3 -B scripts/review-f4.py --index-sha256 "$index_pin" --verify "$trial/release" \
  --signature "$signature" --allowed-signers "$allowed" --revoked "$revoked"
```

用两个 ZIP 和 OpenSSH 运行[失败演练](../scripts/review_f4_test.py)。它生成临时测试密钥，对实际清单验证签名，拒绝内容变化、错误身份、错误命名空间及已吊销签名人，随后清理密钥。演练还覆盖报告替换、写入 `READY` 前中断、缺少文件、链接和覆盖尝试。

```bash
python3 -B scripts/review_f4_test.py --index-sha256 "$index_pin" \
  --linux "$trial/release/fons-fea5bee-linux-amd64.zip" \
  --windows "$trial/release/fons-fea5bee-windows-amd64.zip"
```

`python3 -B scripts/review-f4.py --index-sha256 "$index_pin" --require-public` 预期以非零退出。[发行许可](third-party.zh-CN.md)、正式命名与来源、生产签名与吊销、Go SDK 公开冻结、最低系统和服务矩阵、ARM64 以及物理恢复仍待解决。工具不会发布、打标签、上传或更改运行中的部署。
