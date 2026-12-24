# 各构建的第三方组件

[English](third-party.md) | 简体中文

[清单](third-party.json) 记录了 [O02](detailed-design/README.zh-CN.md) 对依赖的核查。Fons 及其 SDK 的分发许可仍由维护者决定。这份核查不授予 Fons、外部服务或其二进制文件的分发权。

## 复核方法

使用 Linux amd64、Go 1.26.0、Node 24、Python 3.11 或更高版本及可信源码。在干净的模块缓存中准备锁定依赖，按[工作区说明](f2-workspace.zh-CN.md)构建三个项目。相同 Go 工具链下成功的 [F2 验收](f2-acceptance.zh-CN.md)也能准备 Web 输入。仅准备阶段可能需要网络。

```bash
go mod download
for project in web examples/web/editor examples/web/inspector; do
  (cd "$project" && npm ci --ignore-scripts --no-audit --no-fund && npm run build) || exit 1
done
python3 -B scripts/verify_licenses_test.py
npm run verify:licenses -- --notices "$(mktemp -d)/notices"
```

[校验器](../scripts/verify-licenses.py)关闭 Go 模块下载，逐一对比审阅过的锁文件摘要、Go 包列表、模块校验和、内置模块、npm 安装元数据、本地 SDK 副本、Web 制品字节和原始许可声明摘要，不会改写基线。输入变更后，先复核上游条款、受影响构建和声明，再通过双语决策记录更新清单。干净安装还会校验各锁文件声明的 npm 归档完整性。

只校验时可省略 `--notices`。导出须使用仓库外的新目录。在 `index.json` 中查找相应构建的 `components` 列表。组件的 `files` 将上游文件名映射到 SHA-256。保留对应 `<摘要>.txt` 原文、署名及适用的专利条款。导出覆盖全部构建与工具，共 41 个不同文件。机器清单本身只保存摘要和元数据。

## 覆盖范围与说明

16 个 Go 组合包括每个 amd64 目标各六种[命令构建](f2-workspace.zh-CN.md)、三种可选 Windows 服务及独立的 WASI 客体。六种构建包含[离线工具](f3-recovery.zh-CN.md)。核对 21 个外部 Go 模块、Go 本身、工具链自带的四个模块及嵌入的 IANA 2025c 数据。默认构建在 Linux 仍选择 151 个包，在 Windows 为 168 个包。在 Linux 上生成的 Windows 依赖表仅作为静态证据。包选择发生在链接器清理未使用代码之前。

组件的 `license` 标识上游主要许可，还应查看附带声明。例如 modernc.org/sqlite 转译公有领域的 SQLite 3.54.1 合并源码，modernc.org/libc 包含 musl 等声明。上游清单还涉及测试专用和未选代码。所选组合均未导入 sqlite-vec 或可选的 SQLite vfs 包。Wasm 构建保留 wazero 声明。时区条目保留工具链的公有领域说明。

[Web 锁](web-v1.zh-CN.md)为共享运行时选定 react、react-dom 19.3.1 和 scheduler 0.28.0。两个插件都没有捆绑私有副本。另有七个包用于构建或测试。26 个可选 esbuild 平台包只记录锁文件元数据。其二进制文件、浏览器、PostgreSQL 17.12、Redis 8.0.2 和操作系统均由外部提供。随产品分发这些程序、其他构建、修改过的上游组件或容器都需单独复核。
