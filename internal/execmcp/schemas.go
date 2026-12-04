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

var execTool = &mcp.Tool{
	Name:        "exec",
	Title:       "Execute bridge command",
	Description: "Run one shell command on the bridge host and return exit code, signal, timeout state, merged output, and an outputId for the complete log.",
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
