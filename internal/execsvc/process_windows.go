//go:build windows

package execsvc

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type processTree struct {
	job windows.Handle
	pid int
}

func startTree(cmd *exec.Cmd) (*processTree, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	job, _ := windows.CreateJobObject(nil, nil)
	if job != 0 {
		info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
		info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
		if _, err := windows.SetInformationJobObject(
			job,
			windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&info)),
			uint32(unsafe.Sizeof(info)),
		); err != nil {
			_ = windows.CloseHandle(job)
			job = 0
		}
	}
	if err := cmd.Start(); err != nil {
		if job != 0 {
			_ = windows.CloseHandle(job)
		}
		return nil, err
	}
	tree := &processTree{job: job, pid: cmd.Process.Pid}
	if job != 0 {
		handle, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
		if err != nil {
			_ = windows.CloseHandle(job)
			tree.job = 0
			return tree, nil
		}
		assignErr := windows.AssignProcessToJobObject(job, handle)
		_ = windows.CloseHandle(handle)
		if assignErr != nil {
			_ = windows.CloseHandle(job)
			tree.job = 0
		}
	}
	return tree, nil
}

func (t *processTree) terminate(_ time.Duration) {
	if t.job != 0 {
		_ = windows.TerminateJobObject(t.job, 1)
		return
	}
	_ = exec.Command("taskkill.exe", "/PID", strconv.Itoa(t.pid), "/T", "/F").Run()
}

func (t *processTree) close() {
	if t.job != 0 {
		_ = windows.CloseHandle(t.job)
		t.job = 0
	}
}

func processExitStatus(state *os.ProcessState) (*int, *string) {
	if state == nil {
		return nil, nil
	}
	code := state.ExitCode()
	if code < 0 {
		return nil, nil
	}
	return &code, nil
}
