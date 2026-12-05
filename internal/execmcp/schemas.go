package execmcp

import (
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func raw(value string) json.RawMessage {
	return json.RawMessage(value)
}

func boolPtr(value bool) *bool {
	return &value
}

var bashSchema = raw(`{
  "$schema": "http://json-schema.org/draft-07/schema#",
  "type": "object",
  "properties": {
    "command": {"type": "string", "description": "Shell command to execute."},
    "timeout": {"type": "integer", "minimum": 1, "maximum": 3600000, "description": "Timeout in milliseconds. Defaults to 120000."},
    "workdir": {"type": "string", "description": "Working directory. Defaults to the bridge workspace and must already exist."}
  },
  "required": ["command"]
}`)

var execSchema = raw(`{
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
}`)

var readOutputSchema = raw(`{
  "$schema": "http://json-schema.org/draft-07/schema#",
  "type": "object",
  "properties": {
    "outputId": {"type": "string"},
    "offsetBytes": {"type": "integer", "minimum": 0},
    "maxBytes": {"type": "integer", "minimum": 1, "maximum": 1048576}
  },
  "required": ["outputId"]
}`)

var bashTool = &mcp.Tool{
	Name:  "bash",
	Title: "Run shell command",
	Description: "Run a shell command on the bridge host. This is the preferred shell tool for normal commands. " +
		"Each call starts a fresh synchronous shell process; there is no persistent shell, PTY, or interactive stdin. " +
		"Merged stdout/stderr is returned as plain text. If output exceeds 2000 lines or 51200 bytes, the tail is shown and the complete log is available via read_output(outputId). " +
		"Timeouts and cancellations terminate the process tree. Use workdir instead of cd. " +
		"Non-zero exit codes are normal results, not tool errors.",
	InputSchema: bashSchema,
	Annotations: &mcp.ToolAnnotations{
		DestructiveHint: boolPtr(true),
		OpenWorldHint:   boolPtr(true),
		ReadOnlyHint:    false,
	},
}

var execTool = &mcp.Tool{
	Name:  "exec",
	Title: "Execute bridge command",
	Description: "Advanced shell executor: run one command with optional shell/env/stdin overrides and return a structured JSON result. " +
		"Prefer bash for normal commands; use exec when you need env/stdin/shell control or separate stdout/stderr previews.",
	InputSchema: execSchema,
	Annotations: &mcp.ToolAnnotations{
		DestructiveHint: boolPtr(true),
		OpenWorldHint:   boolPtr(true),
		ReadOnlyHint:    false,
	},
}

var readOutputTool = &mcp.Tool{
	Name:        "read_output",
	Title:       "Read command output",
	Description: "Read a page of the complete output file produced by exec. Text pages use UTF-8; binary pages use base64.",
	InputSchema: readOutputSchema,
	Annotations: &mcp.ToolAnnotations{
		DestructiveHint: boolPtr(false),
		OpenWorldHint:   boolPtr(false),
		ReadOnlyHint:    true,
	},
}
