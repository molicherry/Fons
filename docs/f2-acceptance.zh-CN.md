# F2 在 amd64 上的原生验收

[English](f2-acceptance.md) | 简体中文

[处理器验收](f2a-acceptance.zh-CN.md)界定了冻结的 Wasm 范围与[本地协同恢复](f2a-recovery.zh-CN.md)。[工作区](f2-workspace.zh-CN.md)可单独或同时运行 Web 和数据能力。各构建均有独立的可执行检查。修改运行时、共享导入或发布制品前请查阅 [Web v1 契约](web-v1.zh-CN.md)。

## 如何复现

使用干净的已提交检出、Go 1.26.0、Node 24 和 Python 虚拟环境。安装[校验依赖](../prototypes/f0/requirements.txt)。在 Linux amd64 上提供 Chromium 154、Redis 8.0.2 和使用私有套接字的临时 PostgreSQL 17.12 UTF-8 集群。测试账户须能创建和删除自己的数据库。验收程序会启动临时 Redis 进程，并按各 Web 工程的锁文件分别构建。结果写入检出目录之外的新目录。

```bash
python3 -m pip install -r prototypes/f0/requirements.txt
export FONS_TEST_PG="postgres:///postgres?host=$PG_SOCKET_DIR&sslmode=disable"
export FONS_TEST_REDIS_SERVER="$(command -v redis-server)"
export FONS_F2_BROWSER="$(command -v chromium)"
npm run verify:f2 -- --go "$(command -v go)" --out "$(mktemp -d)/f2"
```

先将 `PG_SOCKET_DIR` 指向运行中的测试服务器的套接字绝对目录。严禁连接业务集群。[Windows Server 2022 工作流](../.github/workflows/f2-workspace.yml)校验 PostgreSQL 二进制压缩包，创建临时回环服务，并使用原生浏览器运行 `npm run verify:f2:windows`。Redis 进程测试、竞态检查和五组负载在 Linux 上执行。默认框架与处理器回归按 [F2a 命令](f2a-acceptance.zh-CN.md)固定旧版 Host。

## 证据核对项

| 范围 | 在 `report.json` 中核对的内容 |
| --- | --- |
| 默认与可选构建 | 默认构建的依赖清单摘要和去符号二进制摘要。独立 Web、数据及组合构建。 |
| A08 | 独立构建图和制品摘要、SDK 生命周期测试、浏览器用例及外部写入后两个视图的渲染。对照 [Web v1 锁定清单](../tests/f2/web-v1.json)。 |
| A01 与 A09 | PostgreSQL 在 P2 确认阻塞，任期与代次变化，所有权谱系不变，已提交效果只有一次，数据源隔离与重连。Linux 另查 Redis 丢回复及重启。 |
| A10 | P8 在事务中写完收件箱与业务效果后让子进程退出。核对回滚、提交后退出、重投及仅一次的业务效果。P9 核对工作进程退出和对账后的外部效果。 |
| SQL 契约 | 两种数据库均执行附件、拒绝非法更新，并在倾斜数据集上选中 `tasks_due`。核对 SQL、计划和状态迁移。 |
| A12 子集 | 按[限定负载](../tests/f2/budget.json)逐轮核对。通知延迟、保存延迟与处理器延迟分别统计。 |
