# Bridge v2 Exec MVP（Go 实施规格）

- 状态：Implemented（MVP；由 `bridge-v3` 扩展，保留为 v2 历史契约）
- 契约版本：`bridge-v2`
- 日期：2026-12-04
- 输入请求：`F:\opencode-laptop-bridge\specs\requests\opencode-shell-parity.md`
- 适用实现：`H:\go-bridge`（单进程 Go Bridge）
- v1 基线：`specs/bridge-behavior-freeze-v1.md`、`specs/bridge-tools-v1.snapshot.json`（保持不变）

## 1. 范围

v2 在保留 v1 全部 15 个工具及其冻结行为的前提下，新增两个工具：

- `exec`：一次调用完成启动、等待、输出收集和结果返回；超时/取消终止整棵进程树。
- `read_output`：按 `outputId` 分页读取完整输出文件。

v2 暴露 17 个原始工具。`start_process` 等 v1 session 工具继续可用，但描述中标记为 legacy；新的非交互命令应优先使用 `exec`。

本 MVP 不实现：

- PTY、REPL、TUI、密码交互。
- 自动重启/watchdog、`/readyz`、健康检查语义变更。
- 后台执行、detach、任务队列。
- HTTP 输出下载端点（输出通过 `read_output` 读取）。

## 2. 版本与兼容

- `ContractVersion = "bridge-v2"`，`APIVersion = 2`。
- v1 的 15 个工具名称、title、annotations、输入 schema 和语义不变；v1 快照文件不覆盖。
- 新增 `specs/bridge-tools-v2.snapshot.json`，包含 17 个工具的精确工具面。
- `start_process` 的描述可以标记 legacy；不得删除或改变其参数与返回语义。
- 现有 OpenCode 客户端需要新增 `laptop_exec` 与 `laptop_read_output` 权限：
  - `laptop_exec`：`ask`
  - `laptop_read_output`：`allow`

## 3. `exec` 工具契约

### 3.1 名称与注解

- 原始名：`exec`；OpenCode 名称：`laptop_exec`。
- Title：`Execute bridge command`
- annotations：`readOnlyHint=false`、`destructiveHint=true`、`openWorldHint=true`。

### 3.2 输入 schema

```json
{
  "$schema": "http://json-schema.org/draft-07/schema#",
  "type": "object",
  "properties": {
    "command": {"type": "string"},
    "workdir": {"type": "string"},
    "timeout_ms": {"type": "integer", "minimum": 1, "maximum": 3600000},
    "shell": {"type": "string"},
    "env": {"type": "object", "additionalProperties": {"type": "string"}},
    "stdin": {"type": "string"}
  },
  "required": ["command"]
}
```

参数规则：

| 字段 | 默认 | 规则 |
| --- | --- | --- |
| `command` | 无 | 非空 string，不含 NUL；不 trim，原样交给 shell |
| `workdir` | `BRIDGE_WORKSPACE` | 必须已存在且为目录；相对路径相对默认 workspace；绝对路径允许；拒绝 NUL 和 Windows drive-relative（`C:foo`） |
| `timeout_ms` | `120000` | 硬超时，整数 1..3600000；到点终止进程树 |
| `shell` | 平台默认 | v1 白名单别名；大小写不敏感，trim 后匹配 |
| `env` | 无 | 合并到清理过 token 的继承环境；key/value 不含 NUL；最多 256 项、总大小 ≤ 64 KiB；token 变量名拒绝 |
| `stdin` | 无 | UTF-8 文本，≤ 1 MiB，不含 NUL；写完后关闭 stdin |

执行方式：

- 使用 `spawn`/`os/exec` 直接设置 `cwd`，不拼接 `cd ... && command`。
- 不加载用户 profile：PowerShell/Pwsh 使用 `-NoProfile -NonInteractive`；bash/zsh/git-bash/fish/sh 使用 `-c`。
- POSIX 使用新进程组；Windows 使用 Job Object（`KILL_ON_JOB_CLOSE`），`taskkill /T /F` 仅作为赋值失败时的回退。
- exec 不是后台任务启动器：正常退出、超时、取消和 bridge 停止都会回收该调用产生的进程树。需要长时间后台运行时使用 v1 `start_process` 或系统服务（`nohup`/`tmux` 不保证逃逸 exec 的进程树回收）。
- 非 0 exit code 是正常结果，不设置 `isError`。

### 3.3 输出

成功时返回 2 空格缩进 JSON 文本，并在 `structuredContent` 中返回同一对象：

```json
{
  "exitCode": 0,
  "signal": null,
  "terminationReason": "exit",
  "timedOut": false,
  "cancelled": false,
  "durationMs": 1234,
  "cwd": "H:\\go-bridge\\data\\workspace",
  "shell": "C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe",
  "output": "...",
  "stdout": "...",
  "stderr": "...",
  "outputBytes": 123456,
  "stdoutBytes": 100000,
  "stderrBytes": 23456,
  "stdoutTruncated": false,
  "stderrTruncated": false,
  "stdoutBinary": false,
  "stderrBinary": false,
  "returnedBytes": 51200,
  "truncated": true,
  "binary": false,
  "encoding": "utf-8",
  "outputId": "7f3a...32hex...",
  "outputPath": "H:\\go-bridge\\data\\outputs\\7f3a...32hex....log"
}
```

字段规则：

- `exitCode`：整数；被信号/超时/取消终止或不可获得时为 `null`。
- `signal`：POSIX 信号名（如 `SIGKILL`）；Windows 或正常退出为 `null`。
- `terminationReason`：`exit` | `signal` | `timeout` | `cancel`。
  - MCP 取消、客户端断开、bridge 停止统一报告 `cancel`；MVP 不区分 `disconnect`。
- `timedOut` / `cancelled`：布尔。
- `durationMs`：从启动到进程树处理完成的毫秒数。
- `cwd`：实际使用的绝对工作目录；`shell`：实际使用的 shell 绝对路径。
- `output`：stdout/stderr 合并后的内联预览。最多 51200 字节或 2000 行（先到者为准）；超限时追加明确截断标记。
- `stdout` / `stderr`：分离的内联预览；各自同样限制 51200 字节或 2000 行，不追加合并标记。
- `outputBytes`：完整原始输出字节数；`returnedBytes`：`output` 的 UTF-8 字节数（含截断标记）。
- `stdoutBytes` / `stderrBytes`：各流完整原始字节数；正常情况下两者之和等于 `outputBytes`。
- `stdoutTruncated` / `stderrTruncated`：对应流内联是否截断。
- `stdoutBinary` / `stderrBinary`：对应流含 NUL 或无效 UTF-8 时为 true；此时该流预览为空字符串。
- `truncated`：内联是否截断；完整内容始终在输出文件中。
- `binary`：输出含 NUL 或不是有效 UTF-8 时为 true；此时 `output` 为空字符串，`encoding` 为 `binary`。
- `encoding`：`utf-8` 或 `binary`。
- `outputId`：32 个小写十六进制字符（128 bit 随机），不可猜测。
- `outputPath`：bridge 主机上的绝对路径，仅用于诊断；客户端应使用 `read_output`。

## 4. `read_output` 工具契约

### 4.1 名称与注解

- 原始名：`read_output`；OpenCode 名称：`laptop_read_output`。
- Title：`Read command output`
- annotations：`readOnlyHint=true`、`destructiveHint=false`、`openWorldHint=false`。

### 4.2 输入 schema

```json
{
  "$schema": "http://json-schema.org/draft-07/schema#",
  "type": "object",
  "properties": {
    "outputId": {"type": "string"},
    "offsetBytes": {"type": "integer", "minimum": 0},
    "maxBytes": {"type": "integer", "minimum": 1, "maximum": 1048576}
  },
  "required": ["outputId"]
}
```

规则：

- `outputId` 必须是 `^[0-9a-f]{32}$`；只按 ID 映射到输出目录，不接受路径。
- `offsetBytes` 默认 0；`maxBytes` 默认 65536，上限 1 MiB。
- 不允许读取输出目录之外的文件；拒绝 symlink 和非普通文件。

### 4.3 返回

JSON 文本 + `structuredContent`：

```json
{
  "outputId": "7f3a...32hex...",
  "offsetBytes": 0,
  "nextOffsetBytes": 65536,
  "maxBytes": 65536,
  "totalBytes": 123456,
  "returnedBytes": 65536,
  "truncated": true,
  "binary": false,
  "encoding": "utf-8",
  "content": "..."
}
```

- 文本模式：`encoding="utf-8"`，`content` 为可解码文本。客户端按 `nextOffsetBytes` 顺序分页时不会切断 UTF-8 字符。
- 二进制模式：分页块含 NUL 或无效 UTF-8（包括调用方传入非字符边界的 `offsetBytes`）时，`encoding="base64"`、`binary=true`、`content` 为 base64。
- `nextOffsetBytes = offsetBytes + returnedBytes`；`truncated` 表示仍有后续字节。
- 输出文件不存在/已清理返回 `not_found`。

## 5. 错误模型

统一格式：

```text
<tool> failed: <code>: <message>
```

| code | 场景 |
| --- | --- |
| `invalid_arguments` | 参数缺失/类型错误/NUL；env/stdin 非法；drive-relative workdir |
| `invalid_timeout` | timeout_ms 非整数或越界 |
| `invalid_shell` | 别名不在白名单或未检测到 |
| `workdir_not_found` | workdir 不存在 |
| `workdir_not_directory` | workdir 不是目录 |
| `spawn_failed` | 无法启动 shell/进程 |
| `output_unavailable` | 输出文件创建/读取/写入失败 |
| `output_quota_exceeded` | 输出目录配额不足 |
| `output_too_large` | 单命令输出超过 `BRIDGE_EXEC_MAX_OUTPUT_BYTES` |
| `concurrency_limit` | 并发 exec 达到上限；retryable=true |
| `cancelled` | 请求在进程启动前已被取消 |
| `process_backend_unavailable` | 进程后端已关闭 |

错误消息可包含 workdir/shell/outputId，但不得包含 token、环境变量值、stdin 内容或输出内容。

## 6. 输出存储、保留与配额

- 目录：`<data>/outputs`（`BRIDGE_OUTPUT_DIR`）。
- 文件：`<outputId>.log`，创建权限 `0600`，完整原始字节。
- 保留期：`BRIDGE_OUTPUT_RETENTION_HOURS`，默认 24 小时。
- 配额：`BRIDGE_OUTPUT_QUOTA_BYTES`，默认 1 GiB；启动时和每小时 best-effort 清理过期文件。
- 配额是运行中硬上限：写入前按增量预留；超出时终止进程、删除本次部分输出并返回 `output_quota_exceeded`。
- 单命令上限：`BRIDGE_EXEC_MAX_OUTPUT_BYTES`，默认 256 MiB；超出时终止进程、删除部分输出并返回 `output_too_large`。
- 新建输出前先清理过期文件；清理后仍超配额返回 `output_quota_exceeded`。
- 输出目录不暴露给 HTTP 文件服务；`read_output` 只能按 ID 读取。

## 6.1 健康检查与 watchdog

- `/healthz` 保持 v1 语义：只表示网关进程存活，返回 `ok`。
- 新增 `GET /readyz`（无鉴权，回环）：检查 MCP listener、进程管理器、exec 服务，以及启用时的文件服务。
- 就绪返回 200：
  ```json
  {"status":"ready","state":"running","fileServiceEnabled":true,"checks":{"mcp":true,"process":true,"exec":true,"fileService":true},"ready":true}
  ```
- 未就绪返回 503，`status="not_ready"`，`checks` 标出失败项。
- watchdog 每 `BRIDGE_WATCHDOG_INTERVAL_SECONDS`（默认 30，0 禁用）检查一次；bridge 运行中检查失败时记录错误、触发 fatal 错误事件并停止 bridge，由 systemd/任务计划等服务管理器重启。
- 正常停止流程先取消 watchdog，避免把关闭中的资源误判为故障。

## 7. 并发

- 并发上限：`BRIDGE_EXEC_MAX_CONCURRENCY`，默认 8，范围 1..64。
- 达到上限时立即返回 `concurrency_limit`，不排队。
- 每次 exec 独立进程、独立输出文件、独立 env/cwd。
- bridge 停止时取消所有活跃 exec 并终止进程树。

## 8. 环境与安全

- 继承环境先移除 `LAPTOP_MCP_TOKEN`、`BRIDGE_FILES_TOKEN`、`SUPERGATEWAY_API_KEY`、`SUPERGATEWAY_API_KEY_FILE`。
- 请求 `env` 中同名 token 变量（Windows 大小写不敏感）一律拒绝为 `invalid_arguments`。
- 不记录 command、output、stdin、env 值或 token 到日志。
- 默认仍只绑定 `127.0.0.1`；`BRIDGE_HOST=0.0.0.0` 是显式 LAN 模式，Bearer token 会在局域网明文传输，只应在可信网络中启用并配合防火墙。
- 输出可能包含敏感信息；输出文件仅 bridge 用户可读，保留 24 小时。
- `exec` 与 `start_process` 一样是通用 shell，不是沙箱。

## 9. 配置

新增环境变量：

| 变量 | 默认值 | 规则 |
| --- | --- | --- |
| `BRIDGE_HOST` | `127.0.0.1` | MCP 与文件服务绑定 IP；`0.0.0.0` 启用 LAN 模式 |
| `BRIDGE_OUTPUT_DIR` | `<data>/outputs` | 相对路径相对项目根 |
| `BRIDGE_OUTPUT_RETENTION_HOURS` | `24` | 整数 1..8760 |
| `BRIDGE_OUTPUT_QUOTA_BYTES` | `1073741824` | 正整数；运行中硬上限 |
| `BRIDGE_EXEC_MAX_CONCURRENCY` | `8` | 整数 1..64 |
| `BRIDGE_EXEC_MAX_OUTPUT_BYTES` | `268435456` | 正整数；单命令输出硬上限 |
| `BRIDGE_WATCHDOG_INTERVAL_SECONDS` | `30` | 整数 0..3600；0 禁用 |

`get_system_info.paths` 追加 `outputs` 字段（加法变化）。

## 10. 验收测试

必须覆盖：

- `exit 0` / `exit 7`：调用成功，exitCode 0/7，非 0 不标 `isError`。
- 超时：`timedOut=true`，进程树在 3 秒内消失。
- 取消：请求 context 取消后进程树消失，`cancelled=true`。
- 大输出：内联截断、`outputId` 完整可取回、无前缀丢失。
- 分离流：`stdout`/`stderr` 预览与字节数正确，合并 `output` 仍包含两路内容。
- 单命令上限：超过 `BRIDGE_EXEC_MAX_OUTPUT_BYTES` 返回 `output_too_large`，部分输出被清理。
- 进度：请求带 progressToken 时，长命令每秒收到递增的 progress 通知（progress/total 为毫秒）。
- NUL/二进制：`binary=true`，`read_output` 返回 base64。
- UTF-8：PowerShell/cmd/git-bash/POSIX 常见中文输出往返。
- workdir：相对/绝对、空格/中文/单引号路径；不存在返回 `workdir_not_found`。
- 环境：bridged shell 读不到 token；请求 env 覆盖生效。
- stdin 往返；超过 1 MiB / 含 NUL 拒绝。
- 并发：上限返回 `concurrency_limit`，输出不串。
- 配额/清理：过期输出被删除；运行中超配额终止命令并返回 `output_quota_exceeded`。
- 就绪：`/readyz` 在正常状态返回 200，禁用文件服务时 `fileServiceEnabled=false` 但就绪。
- watchdog：失败时触发 fatal 事件并停止 bridge（测试可注入短间隔）。
- 工具面：v2 快照 17 个工具精确匹配；v1 快照仍通过其子集测试。

## 11. 后续（v2.1+）

- 更多保留策略与按客户端配额。
- PTY/session 增强、stdio 模式。
- 如需要，为 `read_output` 增加分开的 stdout/stderr 日志文件。
