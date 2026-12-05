package execmcp

import (
	"encoding/json"
	"runtime"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func bashEchoCommand() string {
	if runtime.GOOS == "windows" {
		return "Write-Output bash-ok"
	}
	return "printf 'bash-ok\\n'"
}

func bashExitCommand() string {
	return "exit 7"
}

func bashTruncateCommand() string {
	if runtime.GOOS == "windows" {
		return "Write-Output 'START'; 1..2100 | ForEach-Object { Write-Output ('line-' + $_) }; Write-Output 'END'"
	}
	return "echo START; i=1; while [ $i -le 2100 ]; do echo \"line-$i\"; i=$((i+1)); done; echo END"
}

func bashByteTruncateCommand() string {
	if runtime.GOOS == "windows" {
		return "Write-Output ('x' * 60000)"
	}
	return "head -c 60000 /dev/zero | tr '\\0' x"
}

func bashSleepCommand() string {
	if runtime.GOOS == "windows" {
		return "Start-Sleep -Seconds 5"
	}
	return "sleep 5"
}

func structuredBash(t *testing.T, result *mcp.CallToolResult) map[string]any {
	t.Helper()
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestBashTool(t *testing.T) {
	session := newTestSession(t)
	result := callTool(t, session, "bash", map[string]any{
		"command": bashEchoCommand(),
		"timeout": 10000,
	})
	if result.IsError {
		t.Fatalf("bash failed: %s", toolText(t, result))
	}
	text := toolText(t, result)
	if !strings.Contains(text, "bash-ok") || strings.Contains(text, `"exitCode"`) {
		t.Fatalf("unexpected bash text: %q", text)
	}
	structured := structuredBash(t, result)
	if structured["exitCode"] != float64(0) {
		t.Fatalf("unexpected exitCode: %#v", structured["exitCode"])
	}
	if structured["outputId"] == "" {
		t.Fatalf("missing outputId: %#v", structured)
	}
}

func TestBashTruncatesToTail(t *testing.T) {
	session := newTestSession(t)
	result := callTool(t, session, "bash", map[string]any{
		"command": bashTruncateCommand(),
		"timeout": 30000,
	})
	if result.IsError {
		t.Fatalf("bash failed: %s", toolText(t, result))
	}
	text := toolText(t, result)
	if !strings.HasPrefix(text, "...output truncated...") {
		t.Fatalf("missing truncation prefix: %q", text[:minInt(len(text), 200)])
	}
	if !strings.Contains(text, "outputId") || !strings.Contains(text, "END") {
		t.Fatalf("unexpected truncated text: %q", text[:minInt(len(text), 400)])
	}
	if strings.Contains(text, "START") {
		t.Fatalf("text contains head instead of tail: %q", text[:minInt(len(text), 400)])
	}
	if lines := strings.Count(text, "\n") + 1; lines > 2000 {
		t.Fatalf("visible output has %d lines, OpenCode will truncate again", lines)
	}
	structured := structuredBash(t, result)
	outputID, _ := structured["outputId"].(string)
	if outputID == "" {
		t.Fatalf("missing outputId: %#v", structured)
	}
	page := callTool(t, session, "read_output", map[string]any{
		"outputId": outputID,
		"maxBytes": 200000,
	})
	if page.IsError {
		t.Fatalf("read_output failed: %s", toolText(t, page))
	}
	var readResult struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal([]byte(toolText(t, page)), &readResult); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readResult.Content, "START") || !strings.Contains(readResult.Content, "END") {
		t.Fatalf("full output is incomplete")
	}
}

func TestBashTruncatesBytes(t *testing.T) {
	session := newTestSession(t)
	result := callTool(t, session, "bash", map[string]any{
		"command": bashByteTruncateCommand(),
		"timeout": 30000,
	})
	if result.IsError {
		t.Fatalf("bash failed: %s", toolText(t, result))
	}
	text := toolText(t, result)
	if !strings.HasPrefix(text, "...output truncated...") {
		t.Fatalf("missing truncation prefix: %q", text[:minInt(len(text), 200)])
	}
	if len(text) > 51200 {
		t.Fatalf("byte truncation returned too much text: %d", len(text))
	}
	structured := structuredBash(t, result)
	if structured["truncated"] != true {
		t.Fatalf("expected truncated result: %#v", structured)
	}
	outputID, _ := structured["outputId"].(string)
	page := callTool(t, session, "read_output", map[string]any{
		"outputId": outputID,
		"maxBytes": 100000,
	})
	if page.IsError {
		t.Fatalf("read_output failed: %s", toolText(t, page))
	}
	var readResult struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal([]byte(toolText(t, page)), &readResult); err != nil {
		t.Fatal(err)
	}
	if strings.Count(readResult.Content, "x") != 60000 {
		t.Fatalf("full output has %d x characters", strings.Count(readResult.Content, "x"))
	}
}

func TestBashNonZeroExitIsNotError(t *testing.T) {
	session := newTestSession(t)
	result := callTool(t, session, "bash", map[string]any{
		"command": bashExitCommand(),
		"timeout": 10000,
	})
	if result.IsError {
		t.Fatalf("non-zero exit marked as error: %s", toolText(t, result))
	}
	structured := structuredBash(t, result)
	if structured["exitCode"] != float64(7) {
		t.Fatalf("unexpected exitCode: %#v", structured["exitCode"])
	}
}

func TestBashTimeoutMetadata(t *testing.T) {
	session := newTestSession(t)
	result := callTool(t, session, "bash", map[string]any{
		"command": bashSleepCommand(),
		"timeout": 150,
	})
	if result.IsError {
		t.Fatalf("timeout marked as error: %s", toolText(t, result))
	}
	text := toolText(t, result)
	if !strings.Contains(text, "<shell_metadata>") || !strings.Contains(text, "exceeding timeout 150 ms") {
		t.Fatalf("missing timeout metadata: %q", text)
	}
	structured := structuredBash(t, result)
	if structured["timedOut"] != true || structured["terminationReason"] != "timeout" {
		t.Fatalf("unexpected timeout result: %#v", structured)
	}
}

func TestBashToolErrors(t *testing.T) {
	session := newTestSession(t)
	cases := []struct {
		name string
		args map[string]any
		code string
	}{
		{"missing command", map[string]any{}, "invalid_arguments"},
		{"bad timeout", map[string]any{"command": "exit 0", "timeout": 0}, "invalid_timeout"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := callTool(t, session, "bash", tc.args)
			if !result.IsError || !strings.Contains(toolText(t, result), tc.code) {
				t.Fatalf("expected %s, got %s", tc.code, toolText(t, result))
			}
		})
	}
}

func minInt(left, right int) int {
	if left < right {
		return left
	}
	return right
}
