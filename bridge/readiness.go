package bridge

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"time"
)

func isLoopbackBind(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

type readinessChecks struct {
	MCP         bool `json:"mcp"`
	Process     bool `json:"process"`
	Exec        bool `json:"exec"`
	FileService bool `json:"fileService"`
}

type readinessResponse struct {
	Status             string          `json:"status"`
	State              State           `json:"state"`
	FileServiceEnabled bool            `json:"fileServiceEnabled"`
	Checks             readinessChecks `json:"checks"`
	Ready              bool            `json:"ready"`
}

func (b *Bridge) readiness(res *resources) readinessResponse {
	state := b.State()
	cfg := b.Config()
	response := readinessResponse{
		State:              state,
		FileServiceEnabled: cfg.Files.Enabled,
	}
	response.Checks.MCP = state == StateRunning && res != nil && res.mcpListener != nil
	response.Checks.Process = res != nil && res.manager != nil && !res.manager.Closed()
	response.Checks.Exec = res != nil && res.exec != nil && !res.exec.Closed()
	response.Checks.FileService = true
	if cfg.Files.Enabled {
		response.Checks.FileService = res != nil && res.fileServer != nil && res.filesAvailable() && res.fileServer.Addr() != nil
	}
	response.Ready = response.Checks.MCP && response.Checks.Process && response.Checks.Exec && response.Checks.FileService
	if response.Ready {
		response.Status = "ready"
	} else {
		response.Status = "not_ready"
	}
	return response
}

func (b *Bridge) handleReadyz(w http.ResponseWriter, res *resources) {
	response := b.readiness(res)
	status := http.StatusOK
	if !response.Ready {
		status = http.StatusServiceUnavailable
	}
	payload, err := json.Marshal(response)
	if err != nil {
		http.Error(w, "cannot encode readiness", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(payload)
}

func (b *Bridge) runWatchdog(ctx context.Context, res *resources) {
	defer close(res.watchdogDone)
	interval := b.Config().Watchdog.IntervalSeconds
	if interval <= 0 {
		return
	}
	ticker := time.NewTicker(time.Duration(interval) * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if b.State() != StateRunning {
			continue
		}
		status := b.readiness(res)
		if status.Ready {
			continue
		}
		failed := make([]string, 0, 4)
		if !status.Checks.MCP {
			failed = append(failed, "mcp")
		}
		if !status.Checks.Process {
			failed = append(failed, "process")
		}
		if !status.Checks.Exec {
			failed = append(failed, "exec")
		}
		if !status.Checks.FileService {
			failed = append(failed, "fileService")
		}
		message := "readiness check failed: " + strings.Join(failed, ", ")
		b.log(LevelError, message, map[string]any{
			"component": "bridge",
			"code":      CodeMemberFailed,
			"state":     string(b.State()),
		})
		b.emit(EventError, &ErrorEvent{Code: CodeMemberFailed, Message: message})
		go func() {
			stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = b.Stop(stopCtx)
		}()
		return
	}
}
