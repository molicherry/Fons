# F4.1 • 开发独立应用

[English](f4-tools.md) | 简体中文

私有开发包 `0.1.0-rc.1` 包含 `bin/fons`、`bin/fons-install` 和 `share/`。三者保持相对位置。建议用完整路径调用，以便区分[运行时 CLI](f1-headless.zh-CN.md)。开发使用 Linux 或 Windows amd64 和 Go 1.26.0。先用独立可信渠道取得的摘要核验工具包。项目源码、构建脚本和本地缓存须可信，构建或测试能够执行代码。

## 首次使用

在源码仓库外新建工作目录。路径可含空格。下面使用 POSIX shell。

```sh
F=/absolute/path/to/kit/bin/fons
"$F" doctor
"$F" new --module example.org/inbox inbox
cd inbox
"$F" doctor
"$F" test
"$F" dev --check
"$F" build
"$F" package
```

PowerShell 下执行 `$F = 'C:\kit\bin\fons.exe'` 和 `& $F new --module example.org/inbox inbox`。进入 `inbox` 后依次执行 `& $F doctor`、`& $F test`、`& $F dev --check`、`& $F build` 和 `& $F package`。

`new` 只在当前目录创建新项目。名称以小写字母开头，后跟最多 47 个小写字母、数字或连字符。避免末尾连字符和 Windows 保留名。模块路径各段使用相同字符集。示例域名仅供演示，请换成自己控制的域名。保留 `fons.json` 的字段顺序、LF 换行及模块锁。项目可在没有相邻 Fons 仓库的目录独立构建。

| 模板 | 命令 | 入口 |
| --- | --- | --- |
| Minimal | `fons new inbox` | 本机属主、SQLite 和标准输入输出，不开监听。 |
| Headless | `fons new --template headless queue` | 相同仓储，逐请求检查编辑者与只读者权限。 |
| Web | `fons new --template web board` | Headless 权限、本机回环 HTTP、React 编辑器和界面源码。 |
| Plugin | `fons new --template plugin tidy` | 独立 Go 处理器和 WASI，无 Host 和数据库。 |

## 开发步骤

1. `doctor` 检查工具链和已评审资源。在项目内还会核验项目及模块锁，用私有文件代理解析导入，并执行 `go mod verify`。首次运行填充专用用户缓存。Go 读取本地文件时也可能输出 downloading。工具停用外部工作区覆盖、代理回退、自动切换工具链及继承的构建参数。参见[精确模块评审](f4-freeze.zh-CN.md)。当前工具包仅支持已锁定的 Go 依赖。
2. `dev` 每次运行应用都新建临时数据库。`dev --check` 无需服务凭据，只验证启动和关闭，不接收请求。正常启动先输出一行就绪信息，随后每行接收一个 JSON 对象。关闭输入即可排空退出。持久记录请用安装后的实例。`test` 禁用用例结果缓存，运行独立项目的 Go 测试。
3. 在 `records.go` 中配套修改校验、目标范围、查询、规划和事务。保留历史迁移字符串，下一版在末尾追加语句。保持命令和查询 ID、访问范围、重试窗口、模块版本及依赖兼容。发版时将 `fons.json` 的 `revision` 加一。同一版号下更换程序不能直接覆盖已安装版本。
4. `build` 生成新目录。`package` 即使已有构建结果也会重新编译，生成新的 ZIP。默认输出到 `dist/`，也可用 `--out` 指向父目录已存在的新路径。只有应用支持 `--target linux` 或 `--target windows`，均为 amd64。交叉构建仍需目标系统原生验收。
5. 将 `package` 返回的 ZIP 摘要通过独立可信渠道保存。包内仅有程序、许可材料、元数据和所选展示层或处理器文件，不会自动收录项目目录。请审查源码和 `go:embed`，避免把凭据编入程序。令牌不得放在源码内。后续见[安装指南](f4-install.zh-CN.md)。

### 命令与回执

在 Minimal 项目执行 `fons dev`。先发送第一行，将返回的 `value` 填入后面的 `operation_id` 再逐行发送。若确认丢失，在一小时窗口内用 `result` 查回执，或用相同编号和完全相同的输入重试。换新编号可能导致业务重复执行。

```jsonl
{"action":"new","name":"example.transform.put","data":{"record_id":"one","expected_revision":"0","text":"draft"}}
{"action":"invoke","name":"example.transform.put","operation_id":"REPLACE","data":{"record_id":"one","expected_revision":"0","text":"draft"}}
{"action":"query","name":"example.workspace.get","data":{"record_id":"one"}}
{"action":"result","name":"example.transform.put","operation_id":"REPLACE","data":{"record_id":"one"}}
```

新记录从 `"0"` 开始。每次写入成功版本加一，由业务仓储原子比较版本。文本上限为 1,024 个 UTF-8 字节。每行长度须低于配置上限，默认为 65,536 字节。每次返回值或公开错误码。进程异常退出时先按结果未知处理，查清后再继续。

### Headless 与 Web

由私有启动器注入两个独立随机的 32 字节小写十六进制密钥，对应 `FONS_EDITOR_TOKEN` 和 `FONS_READER_TOKEN`。通过私有管道在每个请求的 `token` 字段传入所选密钥。编辑者可写，只读者可看投影和回执，但不可查看 `private` 记录。重放也要复核原始回执范围。示例使用两个进程级身份，面向多人服务前请替换为自己的鉴权、过期和撤销策略。

Web 输出回环 `url`。在私有控制管道发送 `{"action":"session","token":"REPLACE"}`，本机打开网址，将 `value.token` 粘贴到会话表单。保持管道打开。凭据不进入网址或日志。示例保存时去掉首尾 ASCII 空格并将 ASCII 字母转成大写。

未修改界面时直接使用固定的 [Web SDK v1](web-v1.zh-CN.md) 运行时与编辑器。自定义界面时使用 Node 24，在项目执行 `npm ci --prefix ui --ignore-scripts --no-fund --no-audit`。已有 npm 缓存可加 `--offline`。修改 `ui/index.tsx` 和 `ui/editor.css` 后，工具会用本地依赖检查类型并构建编辑器。运行时、SDK、插件身份、文件名和锁保持固定。安装后的应用不运行 npm 或 Node。

### 处理器

先执行 `fons test`，再将 `{"abi":"processor/v1","invocation_id":"sample","input":{"text":"  hi  "}}` 通过管道传给 `fons dev`。`build` 生成的 `plugin/` 含 Wasm 模块、契约、清单和完整性索引。把该目录、`release` 摘要和项目 ID 交给[现有处理器 Host](f2a-processors.zh-CN.md)。安装、授权、激活和绑定保持独立。应用安装器拒绝处理器 ZIP。详见 [ABI](processor-v1.zh-CN.md)。不要为了启动不兼容插件而扩大权限。
