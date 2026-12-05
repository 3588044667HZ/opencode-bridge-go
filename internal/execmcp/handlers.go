package execmcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"go-bridge/internal/execsvc"
	"go-bridge/internal/jsonutil"
)

type execArgs struct {
	Command   *string           `json:"command"`
	Workdir   *string           `json:"workdir"`
	TimeoutMS *float64          `json:"timeout_ms"`
	Shell     *string           `json:"shell"`
	Env       map[string]string `json:"env"`
	Stdin     *string           `json:"stdin"`
}

type readOutputArgs struct {
	OutputID    *string  `json:"outputId"`
	OffsetBytes *float64 `json:"offsetBytes"`
	MaxBytes    *float64 `json:"maxBytes"`
}

func Register(server *mcp.Server, service *execsvc.Service) {
	registerBash(server, service)
	server.AddTool(execTool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		ctx, cancel := requestScopedContext(ctx, req)
		defer cancel()
		var args execArgs
		if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
			return errorResult("exec", execsvc.NewError("invalid_arguments", "%v", err)), nil
		}
		if args.Command == nil {
			return errorResult("exec", execsvc.NewError("invalid_arguments", "command is required")), nil
		}
		timeoutMS := 120000.0
		if args.TimeoutMS != nil {
			timeoutMS = *args.TimeoutMS
		}
		if !isInteger(timeoutMS) || timeoutMS < 1 || timeoutMS > 3600000 {
			return errorResult("exec", execsvc.NewError("invalid_timeout", "timeout_ms must be an integer between 1 and 3600000")), nil
		}
		options := execsvc.StartOptions{
			Command: *args.Command,
			Timeout: time.Duration(timeoutMS) * time.Millisecond,
			Env:     args.Env,
		}
		if args.Workdir != nil {
			options.Workdir = *args.Workdir
		}
		if args.Shell != nil {
			options.ShellAlias = *args.Shell
		}
		if args.Stdin != nil {
			options.Stdin = *args.Stdin
		}
		if token := req.Params.GetProgressToken(); token != nil && req.Session != nil {
			progressCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			started := time.Now()
			total := timeoutMS
			go func() {
				ticker := time.NewTicker(time.Second)
				defer ticker.Stop()
				for {
					select {
					case <-progressCtx.Done():
						return
					case <-ticker.C:
						progress := float64(time.Since(started).Milliseconds())
						if progress > total {
							progress = total
						}
						_ = req.Session.NotifyProgress(progressCtx, &mcp.ProgressNotificationParams{
							ProgressToken: token,
							Progress:      progress,
							Total:         total,
							Message:       "exec running",
						})
					}
				}
			}()
		}
		result, err := service.Start(ctx, options)
		if err != nil {
			return errorResult("exec", err), nil
		}
		return jsonResult("exec", "io_error", result), nil
	})

	server.AddTool(readOutputTool, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args readOutputArgs
		if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
			return errorResult("read_output", execsvc.NewError("invalid_arguments", "%v", err)), nil
		}
		if args.OutputID == nil || *args.OutputID == "" {
			return errorResult("read_output", execsvc.NewError("invalid_arguments", "outputId is required")), nil
		}
		options := execsvc.ReadOptions{OutputID: *args.OutputID}
		if args.OffsetBytes != nil {
			if !isInteger(*args.OffsetBytes) || *args.OffsetBytes < 0 || *args.OffsetBytes > math.MaxInt64 {
				return errorResult("read_output", execsvc.NewError("invalid_arguments", "offsetBytes must be an integer greater than or equal to 0")), nil
			}
			options.OffsetBytes = int64(*args.OffsetBytes)
		}
		if args.MaxBytes != nil {
			if !isInteger(*args.MaxBytes) || *args.MaxBytes < 1 || *args.MaxBytes > execsvc.MaxReadBytes {
				return errorResult("read_output", execsvc.NewError("invalid_arguments", "maxBytes must be an integer between 1 and %d", execsvc.MaxReadBytes)), nil
			}
			options.MaxBytes = int(*args.MaxBytes)
		}
		result, err := service.Read(options)
		if err != nil {
			return errorResult("read_output", err), nil
		}
		return jsonResult("read_output", "io_error", result), nil
	})
}

func requestScopedContext(ctx context.Context, req *mcp.CallToolRequest) (context.Context, context.CancelFunc) {
	if req == nil || req.Extra == nil || req.Extra.Context == nil {
		return ctx, func() {}
	}
	scoped, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(req.Extra.Context, cancel)
	return scoped, func() {
		stop()
		cancel()
	}
}

func jsonResult(tool, fallback string, value any) *mcp.CallToolResult {
	data, err := jsonutil.MarshalIndent(value)
	if err != nil {
		return errorResult(tool, execsvc.NewError(fallback, "cannot encode result: %v", err))
	}
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: string(data)}},
		StructuredContent: value,
	}
}

func errorResult(tool string, err error) *mcp.CallToolResult {
	code := "io_error"
	retryable := false
	message := err.Error()
	var execErr *execsvc.Error
	if errors.As(err, &execErr) {
		code = execErr.Code
		retryable = execErr.Retryable
		message = execErr.Message
	}
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("%s failed: %s: %s", tool, code, message)}},
		StructuredContent: map[string]any{
			"code":      code,
			"retryable": retryable,
		},
	}
}

func isInteger(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && math.Trunc(value) == value
}
