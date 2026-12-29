# Fons 0.1.0-rc.1 • amd64 私有评审

[English](f4-quick.md) | 简体中文

仅用于可信、单人管理的 Linux 或 Windows amd64 机器。解压前从独立可信渠道取得整个包的 SHA-256，用 `sha256sum FILE` 或 `(Get-FileHash FILE -Algorithm SHA256).Hash` 比较。解压到新的私有目录，Windows 建议使用较短的本地路径。保留 `manifest.json` 和许可材料。清单记录每个交付文件的大小与摘要，本身不能证明来源。此包不授予公开发行或生产发布权限。

## 开发包

保持 `bin` 与 `share` 的相对位置。用本包 `bin/fons` 或 `bin\fons.exe` 的完整路径。安装 Go 1.26.0，在可写目录执行 `fons doctor` 和 `fons new inbox`。进入 `inbox`，执行 `fons doctor`、`fons test`、`fons dev --check`、`fons build` 和 `fons package`。最后一步给出 `dist` 中 ZIP 的摘要，请另行保存。用 `fons help` 查看其他模板。随包的 `examples/releasebook` 也可用这些工具构建。

## 运行包

部署机无需编译器、Node、数据库服务或包仓库。使用随包的 `bin/fons-install` 或 `bin\fons-install.exe`。下面的命令请换成绝对路径和相应应用 ZIP 的小写摘要。运行包在 `applications` 中提供两个版本，也可自行打包应用安装。

```text
fons-install install --root DIR --package REV1.zip --sha256 DIGEST1
fons-install status --root DIR
fons-install upgrade --root DIR --expect CURRENT --package REV2.zip --sha256 DIGEST2
fons-install rollback --root DIR --expect CURRENT
fons-install run --root DIR
fons-install uninstall --root DIR --expect CURRENT
fons-install install --root DIR --expect CURRENT --package REV1.zip --sha256 DIGEST1
```

在包目录外的本机磁盘使用新的实例根目录。每次将 `CURRENT` 换成最新状态中的 `selection`，同一时刻仅执行一项操作。关闭标准输入可停机。台账要求通过 `FONS_INTAKE_TOKEN` 和 `FONS_REVIEW_TOKEN` 提供两个不同的 32 字节随机密钥，编码为小写十六进制。使用可信启动器和私有管道。首行是就绪信息。用登记令牌替换占位值，发送 `{"action":"query","name":"ledger.get","token":"REPLACE","data":{"state":"pending"}}` 查看待复核记录。台账初始为空，复核不影响 CI 或发布。

台账还支持单次操作。用私有启动器将 `FONS_CALLER_TOKEN` 设置为授权调用方令牌。执行 `fons-install run --root DIR -- queue pending`，或在相同前缀后使用 `show RUN_ID`、`audit RUN_ID`。用标准输入向 `import` 传入有界 JSON 数组，格式见开发包的 `examples/releasebook/observations.json`。相同记录重复导入会跳过。向 `review` 传入一份显式复核决定，包含 `run_id`、值为 `"1"` 的 `expected_revision`、检查记录得到的 `evidence_sha256`、取值为 `confirmed` 或 `flagged` 的 `state` 和非空的 `reason`。保留返回的操作编号，供对账使用。

升级时把停机数据复制到新目录。启动本身即可改变数据摘要并阻止回退。显式放行前须在外部核对差异。禁止删除锁文件或直接运行版本目录内的程序。卸载保留数据和配置，重装须使用卸载时的原包。请独立备份整个停机目录和原始应用包。试点上限为 64 代，每代数据最多 256 MiB。使用真实记录前请阅读仓库中的完整开发、安装和试点指南。
