package execmcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"go-bridge/internal/execsvc"
)

func newTestService(t *testing.T) *execsvc.Service {
	t.Helper()
	root := t.TempDir()
	cfg := execsvc.DefaultConfig()
	cfg.Workspace = filepath.Join(root, "workspace")
	cfg.OutputDir = filepath.Join(root, "outputs")
	cfg.Env = os.Environ()
	service, err := execsvc.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = service.Close(ctx)
	})
	return service
}

func callTool(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func toolText(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	if len(result.Content) == 0 {
		t.Fatal("tool returned no content")
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("unexpected content type: %T", result.Content[0])
	}
	return text.Text
}

func TestExecTools(t *testing.T) {
	session := newTestSession(t)
	result := callTool(t, session, "exec", map[string]any{
		"command":    "echo exec-ok",
		"timeout_ms": 10000,
	})
	if result.IsError {
		t.Fatalf("exec failed: %s", toolText(t, result))
	}
	var execResult execsvc.Result
	if err := json.Unmarshal([]byte(toolText(t, result)), &execResult); err != nil {
		t.Fatal(err)
	}
	if execResult.ExitCode == nil || *execResult.ExitCode != 0 || !strings.Contains(execResult.Output, "exec-ok") {
		t.Fatalf("unexpected exec result: %#v", execResult)
	}
	page := callTool(t, session, "read_output", map[string]any{
		"outputId": execResult.OutputID,
		"maxBytes": 100,
	})
	if page.IsError {
		t.Fatalf("read_output failed: %s", toolText(t, page))
	}
	var readResult execsvc.ReadResult
	if err := json.Unmarshal([]byte(toolText(t, page)), &readResult); err != nil {
		t.Fatal(err)
	}
	if readResult.TotalBytes != execResult.OutputBytes || !strings.Contains(readResult.Content, "exec-ok") {
		t.Fatalf("unexpected read result: %#v", readResult)
	}
}

func progressCommand() string {
	if runtime.GOOS == "windows" {
		return "Start-Sleep -Milliseconds 2500; Write-Output progress-done"
	}
	return "sleep 2.5; echo progress-done"
}

func TestExecProgressNotifications(t *testing.T) {
	notifications := make(chan *mcp.ProgressNotificationParams, 10)
	session := newTestSession(t, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
			select {
			case notifications <- req.Params:
			default:
			}
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "exec",
		Arguments: map[string]any{
			"command":    progressCommand(),
			"timeout_ms": 10000,
		},
		Meta: mcp.Meta{"progressToken": "progress-test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError {
		t.Fatalf("exec failed: %s", toolText(t, result))
	}
	select {
	case params := <-notifications:
		if fmt.Sprint(params.ProgressToken) != "progress-test" || params.Progress <= 0 || params.Total <= 0 {
			t.Fatalf("unexpected progress: %#v", params)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no progress notification received")
	}
}
func TestExecToolErrors(t *testing.T) {
	session := newTestSession(t)
	cases := []struct {
		name string
		args map[string]any
		code string
	}{
		{"missing command", map[string]any{}, "invalid_arguments"},
		{"bad timeout", map[string]any{"command": "exit 0", "timeout_ms": 0}, "invalid_timeout"},
		{"bad shell", map[string]any{"command": "exit 0", "shell": "nope"}, "invalid_shell"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := callTool(t, session, "exec", tc.args)
			if !result.IsError || !strings.Contains(toolText(t, result), tc.code) {
				t.Fatalf("expected %s, got %s", tc.code, toolText(t, result))
			}
		})
	}
	missing := callTool(t, session, "read_output", map[string]any{"outputId": "0123456789abcdef0123456789abcdef"})
	if !missing.IsError || !strings.Contains(toolText(t, missing), "not_found") {
		t.Fatalf("expected not_found, got %s", toolText(t, missing))
	}
}
