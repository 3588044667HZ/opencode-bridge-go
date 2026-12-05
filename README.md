# go-bridge

Go backend for the OpenCode laptop bridge.

- Behavior contract: `specs/bridge-behavior-freeze-v1.md` (v1 tools), `specs/bridge-v2-exec.md` (v2 exec), and `specs/bridge-v3-bash.md` (v3 bash)
- Object API: `specs/bridge-object-api.md`

## Build

```powershell
go build -o bin/process-backend.exe ./cmd/process-backend
go build -o bin/go-bridge.exe ./cmd/go-bridge
```

## Test

```powershell
go test ./...
go vet ./...
```

Full local gate (gofmt + build + vet + verbose tests):

```powershell
powershell -ExecutionPolicy Bypass -File scripts/check.ps1
```

```bash
bash scripts/check.sh
```

CI runs the same checks on Windows and Linux in `.github/workflows/ci.yml`.

The build pins a local copy of `github.com/modelcontextprotocol/go-sdk` under
`third_party/go-sdk`. Its one-line annotation serialization patch keeps
`tools/list` byte-compatible with the frozen v1/v2 snapshots; see
`third_party/go-sdk/PATCH.md`.

## Packaging

```powershell
powershell -ExecutionPolicy Bypass -File scripts/package.ps1 -Version 0.1.0
```

This creates `dist/go-bridge-<version>-windows-amd64.zip` and
`dist/go-bridge-<version>-linux-amd64.tar.gz`. Each package contains both
binaries, `README.md`, `specs/`, `deploy/`, `.env.example`, and
`opencode.example.json`. On Linux, run `bash start.sh`; it restores the
executable bits and starts the bridge. Alternatively run
`chmod +x go-bridge process-backend`.

## Binaries

- `process-backend.exe`: MCP stdio server exposing the five process tools. Reads `BRIDGE_WORKSPACE` and `BRIDGE_SHELL`.
- `go-bridge.exe`: MCP Streamable HTTP server exposing all 18 bridge tools: process, `bash`, `exec`, `read_output`, workspace files, staging, system info, clipboard, and screenshot. Also serves the optional HTTP file service.

## Run

```powershell
.\bin\go-bridge.exe
```

The CLI loads `<cwd>/.env`, reads the environment, and runs the Bridge object. Stop it with Ctrl+C.

## Go API

`go-bridge` exposes the runtime as a library:

```go
import "go-bridge/bridge"

instance := bridge.NewBridge(bridge.Options{
    Config:  bridgeConfig,
    Secrets: bridge.Secrets{MCPToken: mcpToken, FilesToken: filesToken},
    Env:     environment,
})
if err := instance.Start(ctx); err != nil {
    // handle startup failure
}
defer instance.Stop(context.Background())
```

`Start`, `Stop`, `Health`, `Diagnostics`, `Addresses`, `WaitForReady`, `ShellSummary`, and `On` follow `specs/bridge-object-api.md`; bridge-v2 adds the `Outputs` config block, and bridge-v3 exposes 18 expected tools with `bash` as the normal shell entry point.

## Configuration

Copy `.env.example` to `.env` and set `LAPTOP_MCP_TOKEN`. Uncomment
`BRIDGE_FILES_TOKEN` to enable the HTTP file service.

`go-bridge.exe` requires `LAPTOP_MCP_TOKEN`.

| Variable | Default | Notes |
| --- | --- | --- |
| `BRIDGE_HOST` | `127.0.0.1` | Bind IP for MCP and file service; `0.0.0.0` enables LAN access |
| `BRIDGE_PORT` | `8765` | MCP port |
| `BRIDGE_DATA_DIR` | `<cwd>/data` | Data root |
| `BRIDGE_WORKSPACE` | `<data>/workspace` | File-tool root and default process workdir |
| `BRIDGE_FILES_PORT` | `8766` | Must differ from `BRIDGE_PORT` |
| `BRIDGE_FILES_TOKEN` | unset | Unset disables the HTTP file service; must differ from the MCP token |
| `BRIDGE_MAX_FILE_BYTES` | `536870912` | HTTP upload size limit |
| `BRIDGE_STAGING_QUOTA_BYTES` | `2147483648` | Inbox plus outbox quota; must be at least the upload limit |
| `BRIDGE_SCREENSHOT_BACKEND` | `auto` | `auto`, `ffmpeg`, or `powershell` |
| `BRIDGE_SHELL` | platform default | Validated shell alias |
| `BRIDGE_OUTPUT_DIR` | `<data>/outputs` | `exec` full-output directory |
| `BRIDGE_OUTPUT_RETENTION_HOURS` | `24` | Output retention, 1..8760 hours |
| `BRIDGE_OUTPUT_QUOTA_BYTES` | `1073741824` | Output directory quota |
| `BRIDGE_EXEC_MAX_CONCURRENCY` | `8` | Concurrent `exec` limit, 1..64 |
| `BRIDGE_EXEC_MAX_OUTPUT_BYTES` | `268435456` | Per-command output limit; exceeding it terminates the command |
| `BRIDGE_WATCHDOG_INTERVAL_SECONDS` | `30` | Readiness watchdog interval; `0` disables, max 3600 |

Endpoints:

- MCP: `http://<BRIDGE_HOST>:8765/mcp` (default `127.0.0.1`)
- Files: `http://<BRIDGE_HOST>:8766/files` (only when `BRIDGE_FILES_TOKEN` is set)
- Health: `http://<BRIDGE_HOST>:8765/healthz` (gateway only)
- Readiness: `http://<BRIDGE_HOST>:8765/readyz` (checks process/exec/file service; `200` ready, `503` not ready)

Screenshots are saved under `<data>/screenshots` with 7-day retention and are inlined up to 4 MiB. Clipboard and screenshot tools depend on the host session; use `get_system_info` to inspect the detected backends before calling them.

## Bash (v3)

`bash` is the normal shell tool and intentionally mirrors OpenCode's local shell interface: `command`, `timeout` (milliseconds, default 120000), and `workdir`. It runs one fresh synchronous process, merges stdout/stderr, and returns plain text with the tail preview (2000 lines / 51200 bytes). Truncated output points to `read_output(outputId)` for the complete log. Timeout, MCP cancellation, and HTTP request disconnect kill the process tree.

```json
{"command": "make test", "workdir": "project", "timeout": 600000}
```

`exec` remains available for advanced use: explicit `shell`, `env`, `stdin`, JSON-structured results, and separate stdout/stderr previews.

## Exec (v2)

`exec` runs one command and returns `exitCode`, `signal`, `terminationReason`, `timedOut`, `cancelled`, merged output, and an `outputId` for the complete log. Non-zero exits are normal results, not tool errors.

```json
{"command": "make test", "workdir": "project", "timeout_ms": 600000}
```

- `timeout_ms` is a hard timeout (default 120000, max 3600000). Timeout, MCP cancellation, disconnect, and bridge shutdown kill the process tree.
- `workdir` defaults to `BRIDGE_WORKSPACE`; relative paths resolve against it and must already exist.
- `env` overrides are merged into a token-cleaned environment; protected token names are rejected. `stdin` is UTF-8 and limited to 1 MiB.
- Full output is written to `<data>/outputs/<outputId>.log` and expires after 24 hours by default. Inline output is capped at 51200 bytes/2000 lines.
- Output quota is enforced while the command runs; exceeding `BRIDGE_OUTPUT_QUOTA_BYTES` terminates the process and returns `output_quota_exceeded`. Exceeding `BRIDGE_EXEC_MAX_OUTPUT_BYTES` returns `output_too_large`.
- Results include separate `stdout`/`stderr` previews plus `stdoutBytes`/`stderrBytes` and truncation/binary flags; `output` and the full log remain merged.
- If the client supplies an MCP progress token, `exec` sends progress notifications about once per second (elapsed ms / timeout ms).
- `exec` is not a background launcher: it reaps the process tree when the call ends. Use the v1 `start_process` session tools for long-lived background work.
- Use `read_output` with `outputId` (`offsetBytes`, `maxBytes`) to page through the full log. Binary pages use base64.
- PowerShell/cmd output is forced to UTF-8; POSIX shells keep their native UTF-8 output.
- The watchdog checks readiness every `BRIDGE_WATCHDOG_INTERVAL_SECONDS`; a failed check emits a fatal error, stops the bridge, and lets the service manager restart it.

The default workspace moved from `<cwd>/workspace` to `<cwd>/data/workspace`; set `BRIDGE_WORKSPACE` explicitly to keep another location.

Both services bind `127.0.0.1` by default. Setting `BRIDGE_HOST=0.0.0.0` enables LAN access; this is an explicit trust decision: MCP/file Bearer tokens travel over plaintext HTTP, so use it only on a trusted network and restrict the firewall. Tokens never appear in logs.

## Deployment

- `deploy/tailscale.md`: Tailscale Serve routing, ACLs, and verification.
- `deploy/security.md`: trust boundary, token handling, file service, and desktop capabilities.
- `opencode.example.json`: recommended permissions for the 18 `laptop_*` tools.
