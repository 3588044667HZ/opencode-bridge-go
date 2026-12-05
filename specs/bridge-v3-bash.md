# Bridge v3 Bash（Go 实施规格）

- 状态：Implemented
- 契约版本：`bridge-v3`
- 日期：2026-12-05
- 输入请求：`F:\opencode-laptop-bridge\specs\requests\opencode-shell-parity.md`
- 前序版本：`specs/bridge-behavior-freeze-v1.md`、`specs/bridge-v2-exec.md`
- 工具快照：`specs/bridge-tools-v3.snapshot.json`

## 1. 范围

v3 在 v1/v2 的 17 个工具之上新增一个面向普通命令的 `bash` 工具，工具总数为 18。`exec` 继续保留为高级工具；`read_output` 不变。

`bash` 的目标是让 OpenCode 里的 `laptop_bash` 在 LLM 可见的名称、参数和输出形态上尽量接近本地 `bash` 工具，同时复用 v2 的进程树回收、输出落盘、配额和取消机制。

v3 不实现：

- PTY、交互式 stdin、持久 shell 会话。
- `bash` 级别的独立配额或独立输出存储。
- 远端文件路径形式的完整日志；完整日志继续通过 `outputId` + `read_output` 获取。

## 2. 版本与兼容

- `ContractVersion = "bridge-v3"`，`APIVersion = 3`。
- v1 的 15 个工具和 v2 的 `exec`/`read_output` 名称、title、annotations、schema 和语义保持不变。
- 新增 `specs/bridge-tools-v3.snapshot.json`，包含 18 个工具的精确工具面；v1/v2 快照保留。
- OpenCode 权限新增：
  - `laptop_bash`：`ask`
- `laptop_exec` 仍为 `ask`，`laptop_read_output` 仍为 `allow`。

## 3. 名称与注解

- 原始名：`bash`；OpenCode 名称：`laptop_bash`。
- Title：`Run shell command`
- annotations：`readOnlyHint=false`、`destructiveHint=true`、`openWorldHint=true`。

## 4. 输入 schema

```json
{
  "$schema": "http://json-schema.org/draft-07/schema#",
  "type": "object",
  "properties": {
    "command": {
      "type": "string",
      "description": "Shell command to execute."
    },
    "timeout": {
      "type": "integer",
      "minimum": 1,
      "maximum": 3600000,
      "description": "Timeout in milliseconds. Defaults to 120000."
    },
    "workdir": {
      "type": "string",
      "description": "Working directory. Defaults to the bridge workspace and must already exist."
    }
  },
  "required": ["command"]
}
```

规则：

| 字段 | 默认 | 规则 |
| --- | --- | --- |
| `command` | 无 | 非空 string，不含 NUL；原样交给 shell |
| `timeout` | `120000` | 整数 1..3600000 毫秒；不是 `timeout_ms` |
| `workdir` | `BRIDGE_WORKSPACE` | 必须已存在且为目录；相对路径相对默认 workspace；绝对路径允许 |

`bash` 不接受 `shell`、`env`、`stdin`；这些高级能力使用 `exec`。

## 5. 执行语义

- 每次调用启动一个新的同步 shell 进程，不保留跨调用的 cwd/env/shell 状态。
- 无 PTY；交互式命令会等待到超时。
- 使用与 `exec` 相同的 shell 检测、workdir 解析、环境清理和进程树回收。
- 超时、MCP 取消、HTTP 请求断开、bridge 停止都会终止整棵进程树。
- HTTP 断开通过本地 go-sdk 的 `RequestExtra.Context` 传递原始 POST 请求上下文；tool handler 把它与 MCP handler context 合并后传给 exec 服务。
- 非 0 exit code 是正常结果，不设置 `isError`。

## 6. 输出

成功时返回纯文本内容 + `structuredContent`，不返回 JSON 文本。

### 6.1 可见文本

- 合并 stdout/stderr 后取尾部预览：最多 2000 行或 51200 字节（先到者为准）。
- 为避免 OpenCode 的 MCP 输出层再次按 2000 行/50 KiB 截断，截断提示、尾部输出和 `<shell_metadata>` 的**总文本**也控制在 2000 行/51200 字节内；必要时从尾部输出开头再裁掉部分行/字节，保留真正的末尾。
- 截断时文本前缀为：

```text
...output truncated...

Full output saved to outputId: <outputId>
Use read_output with this outputId to read the complete log.

<尾部输出>
```

- 无输出时为 `(no output)`。
- 超时/取消时在末尾追加：

```text
<shell_metadata>
shell tool terminated command after exceeding timeout <timeout> ms. If this command is expected to take longer and is not waiting for interactive input, retry with a larger timeout value in milliseconds.
</shell_metadata>
```

取消时 metadata 为 `User aborted the command`。

- 二进制输出不返回原始字节，返回 `...binary output...` 和 `outputId` 提示；完整内容通过 `read_output`（base64）读取。

### 6.2 structuredContent

`structuredContent` 复用 `execsvc.Result`，至少包含：

- `exitCode`、`signal`、`terminationReason`
- `timedOut`、`cancelled`
- `durationMs`、`cwd`、`shell`
- `output`（本次可见文本）
- `stdout` / `stderr`（各自头部预览）
- `outputBytes`、`stdoutBytes`、`stderrBytes`
- `truncated`、`binary`、`encoding`
- `outputId`、`outputPath`

`outputPath` 仅用于诊断；客户端应使用 `outputId`。

## 7. 与本地 bash 的已知差异

- MCP 客户端自动加 `laptop_` 前缀，因此名称是 `laptop_bash`。
- 完整输出通过 `outputId` + `read_output` 获取，而不是本地文件路径 + Read/Grep。
- `bash` 不接受 `env`/`stdin`/显式 `shell`；这些能力保留在 `exec`。
- `structuredContent` 是本 bridge 的字段集合，不完全等同本地 `metadata`。

## 8. 验收测试

- `echo` 正常输出：文本不是 JSON，`exitCode=0`，有 `outputId`。
- 非 0 exit：不标 `isError`，`exitCode` 正确。
- 2100 行输出：文本以 `...output truncated...` 开头，包含尾部 `END`，不包含头部 `START`；`read_output` 能取回头部。
- 超时：文本包含 `<shell_metadata>` 和 timeout 文案，`timedOut=true`，进程树在宽限期内消失。
- 缺 command / timeout 0：`invalid_arguments` / `invalid_timeout`。
- 工具面：v3 快照 18 个工具精确匹配；v1/v2 快照仍保留并通过各自子集测试。
