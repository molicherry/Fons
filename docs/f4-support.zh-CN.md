# 最低系统与服务组合

[English](f4-support.md) | 简体中文

以下重建命令针对 `40d5627` 保留的评审输入。验证当前分支和历史包，请按 [F4.3 流程](f4-3.zh-CN.md)分别检出相应修订。

2026-12-29 的[评审索引](evidence/f4/amd64-review-20261229/index.json)核定了[私有发行](f4-release.zh-CN.md)和 [Go 源码评审](f4-freeze.zh-CN.md)使用的精确组合。复用结论前请检查[机器规则](../tests/qualification/support.json)并执行[离线复核](f4-production.zh-CN.md)。9 条正向记录分别覆盖 3 种客户端构建、2 种私有包环境、2 项容器冒烟和 2 种工作区环境。不同记录的组件不可混用。

## 原生观测

| 配置 | 实测系统 | 通过范围 |
| --- | --- | --- |
| [Debian](evidence/f4/amd64-review-20261229/debian.json) | Debian 13 amd64、Linux 6.18.64、glibc 2.41、overlay | Go 模块调用方及与 Linux 包完全相同的 CLI 和笔记应用 |
| [Windows](evidence/f4/amd64-review-20261229/windows.json) | Windows Server 2022 amd64、内部版本 10.0.20348、本地固定 NTFS | Go 模块调用方及与 Windows 包完全相同的 CLI 和笔记应用 |
| [Ubuntu](evidence/f4/amd64-review-20261229/ubuntu.json) | Ubuntu 24.04 amd64、Linux 7.0.0-1020-azure、glibc 2.39、ext4 | 源码构建的调用方。默认程序体积、依赖图与 Debian 相同，可执行文件摘要不同。 |

本轮 Linux 原生实测的最低内核为 6.18.64，Windows 最低实测为 Server 2022 内部版本 20348。较早内核、Windows 桌面版、更新的服务器版、其他文件系统和其他 CPU 目标尚未核定。结论不自动延伸至后续版本。AMD64 采用 `GOAMD64=v1`，未覆盖全部 x86-64 处理器和内存规格。两个 ARM64 目标继续暂缓。

[运行 52442317256](https://github.com/molicherry/Fons/actions/runs/52442317256)使用独立的 Windows 和 Ubuntu 原生任务。两者均未上传二进制程序。Go 1.26.0、`CGO_ENABLED=1`、`GOMAXPROCS=4`、模块校验和及独立应用锁文件完全一致。默认 CLI 在 Linux 保持 8,122,633 字节和 151 个包，在 Windows 保持 7,785,472 字节和 168 个包。Debian 和 Windows 的实测程序与 F3 摘要匹配。默认程序未引入 Web、Wasm、额外驱动或发行检查器，运行 CLI 不需要构建或复核工具。

独立[应用工具包](f4-apps.zh-CN.md)在上述三个原生系统通过验收。工具与生成的 amd64 应用使用 `CGO_ENABLED=0` 和 `GOAMD64=v1`。默认对照程序沿用原设置构建。部署时需要本地私有卷，并为所有保留副本留足空间。详见[安装器限制](f4-install.zh-CN.md)。部署机无需开发编译器或可选的编辑器构建依赖。

### 复现 Linux 构建

[补充索引](evidence/f4/amd64-builds-20261229/index.json)将 [Debian 复现结果](evidence/f4/amd64-builds-20261229/debian.json)和 [Ubuntu 任务](https://github.com/molicherry/Fons/actions/runs/52445726371)分别关联至各自的原生程序摘要。其 SHA-256 为 `bb98902e33e6f2353c7a1d0625d3ad8ed95d42cf16d501a93a8998cd16ba96aa`。两个环境分别复现了各自的默认 CLI 和私有笔记应用。两端的四个 Go 工具和两份依赖图一致。排除编译器内建的 `unsafe` 后，cgo 依赖链以外的编译归档全部一致，CLI 共 138 个包，笔记应用共 140 个包。

仅 `net` 与 `runtime/cgo` 直接使用 cgo。两者的编译归档和依赖它们的上层包汇总摘要均有差异。仅改为 `CGO_ENABLED=0` 时，两端构建的两个程序分别逐字节相同。差异由此定位到 cgo 构建路径。两端的 GCC 版本分别为 14.2.0 和 13.3.0，其他系统输入也不同，无法单独归因于 GCC。保留原 `CGO_ENABLED=1` 程序，逐版固定构建环境。对照程序不得用于部署。

下方第一项检查离线核对已存对照结果。第二项在实测 Debian 构建机上复现，需满足[源码评审前提](f4-freeze.zh-CN.md)并预热依赖缓存。该命令核对原程序摘要，并与 [Ubuntu 记录](evidence/f4/amd64-builds-20261229/ubuntu.json)比对对照构建。新结果将记录实际运行的工具提交。

```bash
set -euo pipefail
umask 077
trial=$(mktemp -d)
npm run test:f4:review
python3 -B tests/qualification/builds.py \
  --against docs/evidence/f4/amd64-builds-20261229/ubuntu.json --out "$trial/debian.json"
```

## Linux 动态加载器

原 Linux 包内两个 ELF64 x86-64 程序均需要 `/lib64/ld-linux-x86-64.so.2`、`libc.so.6`，最高使用到 `GLIBC_2.34` 符号。该要求仅适用于这两个程序的加载。满足后仍须核验内核、存储和负载。CLI 的 Go 运行时与网络包使用 cgo。Go 模块 `modernc.org/libc` 有独立版本。

| 固定的用户空间 | glibc | [原始程序实测](evidence/f4/amd64-review-20261229/userspaces.json) |
| --- | --- | --- |
| AlmaLinux 9.9 | 2.34 | 两个程序加载成功。CLI 帮助、应用初始化、写入及重启读回通过。 |
| Ubuntu 22.04 | 2.35 | 相同操作通过。 |
| Debian 11 | 2.31 | 两个程序都因缺少 `GLIBC_2.34` 被加载器拒绝。此组合排除在支持范围之外。 |

三个容器共用 amd64 6.18.64 内核，使用私有临时文件系统和非特权账户，断网、移除全部额外权限、无宿主挂载。这些结果无法证明各发行版自带的内核和持久卷已通过。纯 musl 环境缺少实测加载器。本轮未提供静态发行保证。

复测时将 `pair` 设为已核对的私有目录。使用可信 Linux amd64 主机上的 Docker。第一组命令获取三个[固定镜像](../tests/qualification/libc.py)，探测程序本身不会拉取镜像。复用前先比较报告中的内核版本。

```bash
set -euo pipefail
umask 077
trial=$(mktemp -d)
python3 -B - <<'PY'
import subprocess, sys
sys.path.insert(0, "tests/qualification")
import libc
for name, (_, _, sha) in libc.IMAGES.items():
    image = "docker.io/library/" + name + "@sha256:" + sha
    subprocess.run(["docker", "pull", "--platform=linux/amd64", image], check=True)
PY
python3 -B tests/qualification/libc.py --linux "$pair/fons-fea5bee-linux-amd64.zip" --out "$trial/userspaces.json"
```

## 虚拟机补充启动验证

[客体报告](evidence/f4/amd64-guest-20261229/reboot.json)在 QEMU TCG 下使用 Linux `6.12.117+deb13-cloud-amd64`、glibc 2.41 和全新 ext4 磁盘，对 Linux 原程序执行两次冷启动。在禁用网络的环境中，UID 65534 查询 CLI 帮助并写入一条应用记录。正常卸载后，第二个虚拟机进程挂载同一磁盘并重放原操作。完整回执和记录内容均与第一次一致，记录修订号仍为 1。用另一块全新磁盘复测得到相同报告。

该测试覆盖最小 initramfs 下的模拟内核，九项实测配置保持不变。不能据此核定原生 Debian 安装、物理持久性或降低原生内核下限。

在 Linux amd64 上用非特权账户复现。按 [F3 测试记录](evidence/f3/amd64-recovery-20261226/diagnostics/e40f2b5-linux-media.json)设置对应的可信输入变量，包括 QEMU 数据目录、SeaBIOS、压缩的 `virtio_blk.ko.xz`、静态 BusyBox、`ld-linux-x86-64.so.2` 及 `libc.so.6`。[检查工具](../tests/qualification/reboot.py)在启动前核对已记录的输入摘要。`pair` 指向前述私有包目录。无需 Redis 服务。

```bash
set -euo pipefail
umask 077
trial=$(mktemp -d)
python3 -B tests/qualification/reboot.py --linux "$pair/fons-fea5bee-linux-amd64.zip" \
  --qemu "$qemu" --firmware "$firmware" --bios "$bios" --kernel "$kernel" --module "$module" \
  --busybox "$busybox" --mke2fs "$mke2fs" --loader "$loader" --libc "$libc" --out "$trial/reboot.json"
```

## 服务和可选构建

`fea5bee` 的 [Linux](evidence/f3/amd64-preview-20261227/linux/f3.json) 和 [Windows](evidence/f3/amd64-preview-20261227/windows/f3.json) 记录给出下列最低实测组合，适用于显式构建的工作区。私有 ZIP 仅提供本机 CLI 和独立无界面应用。

| 组件 | Linux amd64 | Windows Server 2022 amd64 |
| --- | --- | --- |
| 主库和业务数据 | SQLite 3.54.1 与 PostgreSQL 17.12 组合，或两者均用 PostgreSQL 17.12 | 相同两种组合 |
| Redis | 8.0.2，缓存和事实分别使用独立进程 | 该组合尚无原生客户端验收 |
| Web | Chromium 154.0.8037.57、Node 24.19.0、npm 11.9.0 | Chromium 159.0.8154.59、Node 24.24.0、npm 11.21.3 |
| 管理与停机 | 本机套接字、权限、SIGTERM 及重启 | 命名管道、SID 及 ACL 检查、可选 SCM 服务、停机及重启 |
| 处理器 | `processor/v1`，Go 1.26.0 客体 | 相同客体。压力测试使用独立于系统卷的本地固定 NTFS 卷。 |

[依赖清单](third-party.zh-CN.md)锁定 modernc SQLite v1.61.0、libc v1.79.0、pgx v5.12.0、go-redis v9.23.0、wazero v1.12.0、React 和 React DOM 19.3.1。[Web SDK 1.0.0](web-v1.zh-CN.md)锁定运行时与插件制品。Node 和 npm 是构建工具。浏览器和数据库服务由外部提供。独立 SDK 演练使用 Python 3.12。复现历史验收时以对应报告中的精确版本为准。

### F3 测试机

[F3 资源预算](../tests/f3/budget.json)规定复现工作区和处理器负载所需的最低主机资源。控制程序记录 Node 的 `os.availableParallelism()` 和 `os.totalmem()`。两项负载均设置 `GOMAXPROCS=4`。下表内存按 MiB 向下取整。

| 目标 | 最低可用并行度 | 最低内存 | 实测可用并行度 | 实测内存 |
| --- | ---: | ---: | ---: | ---: |
| [Linux amd64](evidence/f3/amd64-preview-20261227/linux/processors.json) | 4 | 8,192 MiB | 4 | 18,007 MiB |
| [Windows amd64](evidence/f3/amd64-preview-20261227/windows/processors.json) | 2 | 7,168 MiB | 4 | 16,378 MiB |

这些门槛只适用于测试机。[配置匹配](f4-production.zh-CN.md)核对软件和平台属性。各部署还需单独检查 CPU 配额、内存上限、存储持久性、备份空间和峰值负载。

持久数据需要私有本机槽位、文件锁和同卷发布。参见 [Windows 服务](f2-workspace.zh-CN.md#可选-windows-服务)和[备份流程](f3-recovery.zh-CN.md)。LocalService 只在隔离 runner 上测试。每个部署均需复核服务身份及目录所有权。[F3 预算](f3-acceptance.zh-CN.md)和[延长测量](f3-preview.zh-CN.md#extended)仍绑定原有夹具。不能据此给出通用的最低内存、磁盘容量或吞吐保证。物理断电、介质故障与生产密钥恢复仍待验证。
