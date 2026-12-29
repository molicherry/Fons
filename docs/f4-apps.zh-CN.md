# F4.1 和 F4.2 • 应用工具包与验收

[English](f4-apps.md) | 简体中文

私有候选版 `0.1.0-rc.1` 于 2026-12-29 在三种 amd64 环境中通过验收。新建独立项目请从[开发指南](f4-tools.zh-CN.md)开始，维护实例请看[安装指南](f4-install.zh-CN.md)。[Releasebook 验收台账](releasebook.zh-CN.md)提供带版本迁移的业务流程。两种工具包都含[快速上手说明](f4-quick.zh-CN.md)。

## 选用工具包

- **开发包**含独立的 `fons` 和 `fons-install`、存放[已评审 Go SDK](f4-freeze.zh-CN.md)及锁定依赖的本地文件代理、Web 资源、许可材料和试点源码。请安装 Go 1.26.0。自定义 Web 编辑器时还需 Node 24。生成的项目可独立放在框架仓库外。
- **运行包**含 `fons-install`、两个版本的 Releasebook 应用 ZIP、许可材料和使用说明。运行打包应用无需编译器、SDK 缓存、Node 或数据库服务。安装器支持可信本机单一属主、SQLite 及可选 Web 存储。维护前请独立备份停机目录。卸载保留数据和配置。数据变化后回退须明确对账，系统会保留新版副本，不会自动合并写入。

下列归档均构建自 [`ec4fbef`](https://github.com/molicherry/Fons/commit/ec4fbefd1c919e25d5f3a56d214e15f34e85f038)。解压前请通过独立可信渠道取得 SHA-256 并核对整个文件。包内清单记录每个文件。摘要和验收结果均不授予再分发权。

| 私有 ZIP | 字节 | SHA-256 |
| --- | ---: | --- |
| `fons-developer-0.1.0-rc.1-linux-amd64.zip` | 63,375,999 | `a737915601a6b2fdbc048ebfe0822cfbe8abaacd46f22c1a7b00f3175908e554` |
| `fons-runtime-0.1.0-rc.1-linux-amd64.zip` | 10,735,784 | `13c6de5478dc1ea6edece64a80f055bedd594d6de10f99cb43eb347436326309` |
| `fons-developer-0.1.0-rc.1-windows-amd64.zip` | 63,960,917 | `0478a454a71d07a9f2e8efe30a6b8d2089540520508c7e667f8b489fbc237e63` |
| `fons-runtime-0.1.0-rc.1-windows-amd64.zip` | 11,010,146 | `7bb79cd02a262f7b74049d5ae620e304e78794e0047f26e4b4dbcbe3782235a3` |

## 原生验收

[运行 52459129346](https://github.com/molicherry/Fons/actions/runs/52459129346)只上传了两份报告。Actions 外层 ZIP 内含 `apps.json`，其独立摘要见[索引](evidence/f4/amd64-apps-20261229/index.json)。Debian 与 Ubuntu 的两个 Linux 包完全相同。Windows 两个包也与独立[交叉构建](evidence/f4/amd64-apps-20261229/windows-cross.json)逐字节一致。构建与测试依赖放在独立模块中。各系统的默认 Host 与各自[上轮程序](f4-support.zh-CN.md)一致。

| 报告 | 系统与磁盘 | 浏览器 | 默认 Host 字节 |
| --- | --- | --- | ---: |
| [Debian](evidence/f4/amd64-apps-20261229/debian.json) | 13、Linux 6.18.64、overlay | 154.0.8037.57 | 8,122,633 |
| [Ubuntu](evidence/f4/amd64-apps-20261229/ubuntu.json) | 24.04、Linux 7.0.0-1020-azure、ext4 | 158.0.8127.88 | 8,122,633 |
| [Windows](evidence/f4/amd64-apps-20261229/windows.json) | Server 2022、10.0.20348、NTFS | 159.0.8154.59 | 7,785,472 |

每项原生任务都解压两种工具包，并从随包源码重建试点。[仓库外项目验收](../tooling/starters.py)复现四种模板的应用包，核对命令回执和权限，在真实浏览器验证修改后的 React 界面，并用 F2a Host 运行生成的 `processor/v1` 处理器。框架输入未变化的用例复用[原有 A、E 证据](f3-preview.zh-CN.md)。十种非法创建请求均被拒绝，其中包括覆盖已有目录。

[维护测试](../tooling/lifecycle.py)清空部署进程的 `PATH`，验证九种非法包被拒，并在五个切换或清理位置中断进程。测试覆盖迁移失败、快照损坏、过期选择值、启动器被杀后子进程仍存活、卸载后恢复和原包重装。Web 激活版本沿 `1 → 2 → 1 → 2` 切换。[首轮 Windows 验收](https://github.com/molicherry/Fons/actions/runs/52457116387)发现普通目录副本继承了权限。安装器现已为 Web 目录逐层创建并核对受保护的属主与 SYSTEM 权限。[修正后复测](https://github.com/molicherry/Fons/actions/runs/52457988037)和最终复测均通过。

## 业务试点

[本地试点](evidence/f4/amd64-apps-20261229/trial.json)登记了 12 次真实 Fons 工作流、13 个已完成任务和 10 个制品引用。[元数据核对记录](evidence/f4/amd64-apps-20261229/metadata-check.json)将[输入样本](../pilots/releasebook/observations.json)与仓库的工作流、任务记录及平台提供的制品编号、名称和摘要逐项比对。确认表示元数据相符。应用没有 GitHub 凭据，无权批准发行。

试点运行于 [`22bd74e`](https://github.com/molicherry/Fons/commit/22bd74e24694de4044f8ccc4a6a958ad6f1e4e7e)。台账第 2 版 ZIP 与本次 Linux 候选包中的相同。迁移前复核 1 条，迁移后复核 11 条。重启后保留 24 份回执和 24 条审计事件。12 条记录全部确认，无待复核或需关注项。最终安装器也已从停机实例和另行恢复的副本中读回结果。数据库和本地凭据均在 Git 之外。原生 CI 使用临时实例，每个实例专门标记 1 条需关注项，共 13 条事件。测试决定未写入实际台账。

## 离线复核

从**已包含验收证据**且历史完整的检出开始，准备 Git 和 Python 3.12。用独立渠道确认索引 SHA-256，将它赋给 `pin`。本轮记录为 `d8e18d9e7695c367a6b52071ec4c92e2e4ebfda1737f2e0710a599a62d1ddb8a`。第一条命令核对报告，第二条额外核对四个私有 ZIP 和两个 Actions 原始 ZIP。两个可选路径也可分别提供。

```bash
python3 -B tooling/verify_rc.py --index-sha256 "$pin"
python3 -B tooling/verify_rc.py --index-sha256 "$pin" --private "$packages" --originals "$originals"
```

`packages` 指向含 `linux/` 和 `windows/` 的目录，每个子目录各有两个 ZIP 和 `candidate.json`。`originals` 指向存放原始 Actions 下载文件的目录，分别命名为 `ubuntu.zip` 和 `windows.zip`，保持字节不变。[校验器](../tooling/verify_rc.py)会列明实际复核范围。错误的索引摘要、被改动的 Actions 归档和运行包均被拒绝。[离线任务](../.github/workflows/f4-qualification.yml)无需私有文件即可核对已登记报告，并验证公开发行请求会被拒绝。

## 复现候选包

在实测 Linux 环境准备带源码的 Go 1.26.0、用于构建对照 Host 的 C 编译器、Node 24、Python 3.12 和 Chrome 或 Chromium。使用干净检出。先填充缓存，再关闭代理下载。克隆和新输出目录均放在当前检出目录外。Go 1.26.0 的模块打包器要求实际的 `.git` 目录。关联工作树未通过这项检查。Windows 使用 Chrome 或 Edge，按[原生任务](../.github/workflows/f4-apps.yml)执行。

```bash
set -euo pipefail
umask 077
trial=$(mktemp -d)
git clone --no-hardlinks --no-checkout . "$trial/source"
git -C "$trial/source" checkout --detach ec4fbefd1c919e25d5f3a56d214e15f34e85f038
(
  cd "$trial/source"
  export GOWORK=off GOTOOLCHAIN=local GOMAXPROCS=4
  go mod download
  npm ci --prefix web --ignore-scripts --no-audit --no-fund
  npm ci --prefix examples/web/editor --ignore-scripts --no-audit --no-fund
  export GOPROXY=off
  npm run build --prefix web
  npm run build --prefix examples/web/editor
  (cd tooling && go vet ./... && go test -count=1 ./...)
  python3 -B tooling/accept.py --out "$trial/apps.json"
  mkdir "$trial/packages"
  for target in linux windows
  do
    python3 -B tooling/candidate.py --target "$target" --out "$trial/packages/$target"
  done
)
python3 -B tooling/verify_rc.py --index-sha256 "$pin" --private "$trial/packages"
```

私下保管复现产物和摘要。[生产发行规范](f4-production.zh-CN.md)仍阻止公开发布，`--require-public` 应失败。本轮未创建标签、公开 Go v1 或生产签名，未扩大系统支持承诺。ARM64 和物理断电恢复继续暂缓。

Debian 复测使用已有下载缓存和上述完整克隆。四个 ZIP 和两份 `candidate.json` 均逐字节一致。在另一个全新目录中，命令搜索路径仅保留 Go，用户模块缓存为空，按首次使用说明生成了可安装的项目。装机并重启后，查询结果和回执仍可读。两套安装示例及台账复核样例也已在临时实例中执行。
