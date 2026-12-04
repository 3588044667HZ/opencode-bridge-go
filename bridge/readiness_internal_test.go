package bridge

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadinessAndWatchdogFailure(t *testing.T) {
	root := t.TempDir()
	cfg := Config{
		Version:    1,
		Root:       root,
		DataDir:    filepath.Join(root, "data"),
		Workspace:  filepath.Join(root, "data", "workspace"),
		MCP:        MCPConfig{Host: "127.0.0.1", Port: 0, Path: "/mcp"},
		Files:      FilesConfig{Host: "127.0.0.1", Port: 0, Path: "/files", MaxFileBytes: 1 << 20, StagingQuotaBytes: 4 << 20},
		Watchdog:   WatchdogConfig{IntervalSeconds: 1},
		Screenshot: ScreenshotConfig{Backend: "auto"},
	}
	env := map[string]string{}
	for _, entry := range os.Environ() {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			env[key] = value
		}
	}
	instance := NewBridge(Options{
		Config:  cfg,
		Secrets: Secrets{MCPToken: "readiness-test-token"},
		Env:     env,
	})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = instance.Stop(ctx)
	})
	errorsCh := make(chan *ErrorEvent, 1)
	instance.On(EventError, func(payload any) {
		if event, ok := payload.(*ErrorEvent); ok {
			select {
			case errorsCh <- event:
			default:
			}
		}
	})
	if err := instance.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	instance.mu.RLock()
	res := instance.res
	instance.mu.RUnlock()
	if res == nil || res.exec == nil {
		t.Fatal("missing exec service")
	}
	status := instance.readiness(res)
	if !status.Ready {
		t.Fatalf("expected ready: %#v", status)
	}
	closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := res.exec.Close(closeCtx); err != nil {
		t.Fatal(err)
	}
	status = instance.readiness(res)
	if status.Ready || status.Checks.Exec {
		t.Fatalf("expected exec readiness failure: %#v", status)
	}
	recorder := httptest.NewRecorder()
	instance.handleReadyz(recorder, res)
	if recorder.Code != 503 || !strings.Contains(recorder.Body.String(), `"exec":false`) {
		t.Fatalf("unexpected readyz response: %d %s", recorder.Code, recorder.Body.String())
	}
	select {
	case event := <-errorsCh:
		if event.Code != CodeMemberFailed || !strings.Contains(event.Message, "exec") {
			t.Fatalf("unexpected fatal event: %#v", event)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("watchdog did not emit a fatal event")
	}
	deadline := time.Now().Add(5 * time.Second)
	for instance.State() != StateStopped && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if instance.State() != StateStopped {
		t.Fatalf("watchdog did not stop bridge: %s", instance.State())
	}
}
