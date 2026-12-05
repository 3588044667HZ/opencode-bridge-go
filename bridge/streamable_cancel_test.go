package bridge_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestHTTPDisconnectCancelsExec(t *testing.T) {
	for _, tool := range []string{"exec", "bash"} {
		t.Run(tool, func(t *testing.T) {
			cfg := newTestConfig(t, false)
			secrets := newTestSecrets()
			instance := newTestBridge(t, cfg, secrets, testEnv(), nil)
			if err := instance.Start(context.Background()); err != nil {
				t.Fatal(err)
			}
			if err := instance.WaitForReady(context.Background()); err != nil {
				t.Fatal(err)
			}
			session := connectMCP(t, instance, secrets.MCPToken)
			if session.ID() == "" {
				t.Fatal("missing MCP session ID")
			}
			url := instance.MCPURL()
			if url == nil {
				t.Fatal("missing MCP URL")
			}

			stamp := time.Now().UnixNano()
			startedName := fmt.Sprintf("disconnect-started-%d.txt", stamp)
			finishedName := fmt.Sprintf("disconnect-finished-%d.txt", stamp)
			startedPath := filepath.Join(cfg.Workspace, startedName)
			finishedPath := filepath.Join(cfg.Workspace, finishedName)
			t.Cleanup(func() {
				_ = os.Remove(startedPath)
				_ = os.Remove(finishedPath)
			})

			command := disconnectCommand(startedName, finishedName)
			args := map[string]any{"command": command}
			if tool == "exec" {
				args["timeout_ms"] = 30000
			} else {
				args["timeout"] = 30000
			}
			params := map[string]any{
				"jsonrpc": "2.0",
				"id":      987654,
				"method":  "tools/call",
				"params": map[string]any{
					"name":      tool,
					"arguments": args,
				},
			}
			body, err := json.Marshal(params)
			if err != nil {
				t.Fatal(err)
			}

			reqCtx, cancel := context.WithCancel(context.Background())
			req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, *url, bytes.NewReader(body))
			if err != nil {
				cancel()
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+secrets.MCPToken)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			req.Header.Set("Mcp-Session-Id", session.ID())

			done := make(chan error, 1)
			go func() {
				resp, err := http.DefaultClient.Do(req)
				if resp != nil {
					_, _ = io.Copy(io.Discard, resp.Body)
					_ = resp.Body.Close()
				}
				done <- err
			}()

			deadline := time.Now().Add(5 * time.Second)
			for {
				if _, err := os.Stat(startedPath); err == nil {
					break
				}
				if time.Now().After(deadline) {
					cancel()
					t.Fatalf("command did not start; finished=%v", fileExists(finishedPath))
				}
				time.Sleep(20 * time.Millisecond)
			}
			cancel()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("HTTP request did not unblock")
			}
			time.Sleep(2500 * time.Millisecond)
			if fileExists(finishedPath) {
				t.Fatal("command survived HTTP disconnect")
			}
		})
	}
}

func disconnectCommand(started, finished string) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(
			"New-Item -ItemType File -Path '%s' | Out-Null; Start-Sleep -Seconds 2; New-Item -ItemType File -Path '%s' | Out-Null",
			started,
			finished,
		)
	}
	return fmt.Sprintf("touch %s; sleep 2; touch %s", started, finished)
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
