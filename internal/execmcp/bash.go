package execmcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"go-bridge/internal/execsvc"
)

type bashArgs struct {
	Command *string  `json:"command"`
	Timeout *float64 `json:"timeout"`
	Workdir *string  `json:"workdir"`
}

func registerBash(server *mcp.Server, service *execsvc.Service) {
	server.AddTool(bashTool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args bashArgs
		if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
			return errorResult("bash", execsvc.NewError("invalid_arguments", "%v", err)), nil
		}
		if args.Command == nil {
			return errorResult("bash", execsvc.NewError("invalid_arguments", "command is required")), nil
		}
		timeoutMS := 120000.0
		if args.Timeout != nil {
			timeoutMS = *args.Timeout
		}
		if !isInteger(timeoutMS) || timeoutMS < 1 || timeoutMS > 3600000 {
			return errorResult("bash", execsvc.NewError("invalid_timeout", "timeout must be an integer between 1 and 3600000")), nil
		}
		options := execsvc.StartOptions{
			Command: *args.Command,
			Timeout: time.Duration(timeoutMS) * time.Millisecond,
		}
		if args.Workdir != nil {
			options.Workdir = *args.Workdir
		}
		result, err := service.Start(ctx, options)
		if err != nil {
			return errorResult("bash", err), nil
		}
		callResult, err := bashCallResult(service, result, int64(timeoutMS))
		if err != nil {
			return errorResult("bash", err), nil
		}
		return callResult, nil
	})
}

func bashCallResult(service *execsvc.Service, result *execsvc.Result, timeoutMS int64) (*mcp.CallToolResult, error) {
	text := ""
	truncated := result.Truncated
	binary := result.Binary
	if binary {
		text = binaryOutputNotice(result.OutputID)
	} else {
		tail, err := service.Tail(result.OutputID)
		if err != nil {
			return nil, err
		}
		truncated = tail.Truncated
		binary = tail.Binary
		text = tail.Text
		if binary {
			text = binaryOutputNotice(result.OutputID)
		} else {
			if text == "" {
				text = "(no output)"
			}
			if truncated {
				text = truncationNotice(result.OutputID) + text
			}
		}
	}
	if meta := shellMetadata(result, timeoutMS); meta != "" {
		text += "\n\n<shell_metadata>\n" + meta + "\n</shell_metadata>"
	}
	result.Output = text
	result.ReturnedBytes = len(text)
	result.Truncated = truncated
	result.Binary = binary
	if binary {
		result.Encoding = "binary"
	}
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: text}},
		StructuredContent: result,
	}, nil
}

func truncationNotice(outputID string) string {
	return fmt.Sprintf("...output truncated...\n\nFull output saved to outputId: %s\nUse read_output with this outputId to read the complete log.\n\n", outputID)
}

func binaryOutputNotice(outputID string) string {
	return fmt.Sprintf("...binary output...\n\nFull output saved to outputId: %s\nUse read_output with this outputId to read the complete log.", outputID)
}

func shellMetadata(result *execsvc.Result, timeoutMS int64) string {
	var parts []string
	if result.TimedOut {
		parts = append(parts, fmt.Sprintf(
			"shell tool terminated command after exceeding timeout %d ms. If this command is expected to take longer and is not waiting for interactive input, retry with a larger timeout value in milliseconds.",
			timeoutMS,
		))
	}
	if result.Cancelled {
		parts = append(parts, "User aborted the command")
	}
	return strings.Join(parts, "\n")
}
