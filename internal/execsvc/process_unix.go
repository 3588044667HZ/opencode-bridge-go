//go:build !windows

package execsvc

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

type processTree struct {
	pid int
}

func startTree(cmd *exec.Cmd) (*processTree, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &processTree{pid: cmd.Process.Pid}, nil
}

func (t *processTree) terminate(grace time.Duration) {
	_ = syscall.Kill(-t.pid, syscall.SIGTERM)
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(-t.pid, 0); err != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = syscall.Kill(-t.pid, syscall.SIGKILL)
}

func (t *processTree) close() {
	_ = syscall.Kill(-t.pid, syscall.SIGKILL)
}

func processExitStatus(state *os.ProcessState) (*int, *string) {
	if state == nil {
		return nil, nil
	}
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		label := signalLabel(status.Signal())
		return nil, &label
	}
	code := state.ExitCode()
	if code < 0 {
		return nil, nil
	}
	return &code, nil
}

func signalLabel(signal syscall.Signal) string {
	switch signal {
	case syscall.SIGKILL:
		return "SIGKILL"
	case syscall.SIGTERM:
		return "SIGTERM"
	case syscall.SIGINT:
		return "SIGINT"
	case syscall.SIGHUP:
		return "SIGHUP"
	case syscall.SIGQUIT:
		return "SIGQUIT"
	case syscall.SIGABRT:
		return "SIGABRT"
	case syscall.SIGSEGV:
		return "SIGSEGV"
	case syscall.SIGPIPE:
		return "SIGPIPE"
	default:
		return fmt.Sprintf("SIG%d", int(signal))
	}
}
