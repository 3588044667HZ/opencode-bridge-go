package execsvc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func testService(t *testing.T, mutate func(*Config)) *Service {
	t.Helper()
	root := t.TempDir()
	cfg := DefaultConfig()
	cfg.Workspace = filepath.Join(root, "workspace")
	cfg.OutputDir = filepath.Join(root, "outputs")
	cfg.Env = os.Environ()
	if mutate != nil {
		mutate(&cfg)
	}
	service, err := New(cfg)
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

func requireExecCode(t *testing.T, err error, code string) {
	t.Helper()
	var execErr *Error
	if !errors.As(err, &execErr) {
		t.Fatalf("expected %s, got %v", code, err)
	}
	if execErr.Code != code {
		t.Fatalf("expected %s, got %s (%v)", code, execErr.Code, err)
	}
}

func sleepCommand() string {
	if runtime.GOOS == "windows" {
		return "Start-Sleep -Seconds 10"
	}
	return "sleep 10"
}

func cwdCommand() string {
	if runtime.GOOS == "windows" {
		return "(Get-Location).Path"
	}
	return "pwd"
}

func largeCommand(bytes int) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("Write-Output ('x' * %d)", bytes)
	}
	return fmt.Sprintf("head -c %d /dev/zero | tr '\\0' x", bytes)
}

func binaryCommand() string {
	if runtime.GOOS == "windows" {
		return "[Console]::OpenStandardOutput().Write([byte[]](0,65),0,2)"
	}
	return "printf '\\000A'"
}

func envCommand(name string) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`Write-Output ("env=[" + $env:%s + "]")`, name)
	}
	return fmt.Sprintf(`printf 'env=[%s]' "$%s"`, "%s", name)
}

func stdinCommand() string {
	if runtime.GOOS == "windows" {
		return `$text = [Console]::In.ReadToEnd(); Write-Output $text`
	}
	return "cat"
}

func TestExecExitCodes(t *testing.T) {
	service := testService(t, nil)
	for _, code := range []int{0, 7} {
		result, err := service.Start(context.Background(), StartOptions{
			Command: fmt.Sprintf("exit %d", code),
			Timeout: 10 * time.Second,
		})
		if err != nil {
			t.Fatalf("exit %d failed: %v", code, err)
		}
		if result.ExitCode == nil || *result.ExitCode != code {
			t.Fatalf("expected exit code %d, got %#v", code, result.ExitCode)
		}
		if result.TerminationReason != "exit" || result.TimedOut || result.Cancelled {
			t.Fatalf("unexpected termination: %#v", result)
		}
		if result.OutputID == "" || result.OutputPath == "" {
			t.Fatalf("missing output handle: %#v", result)
		}
		if _, err := os.Stat(result.OutputPath); err != nil {
			t.Fatalf("output file missing: %v", err)
		}
	}
}

func TestExecWorkdirAndShell(t *testing.T) {
	service := testService(t, nil)
	workdir := filepath.Join(service.cfg.Workspace, "sub dir 中文")
	if err := os.MkdirAll(workdir, 0o755); err != nil {
		t.Fatal(err)
	}
	result, err := service.Start(context.Background(), StartOptions{
		Command: cwdCommand(),
		Workdir: workdir,
		Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Cwd != workdir {
		t.Fatalf("unexpected cwd: %s", result.Cwd)
	}
	if !filepath.IsAbs(result.Shell) {
		t.Fatalf("shell must be absolute: %s", result.Shell)
	}
	if !strings.Contains(result.Output, workdir) {
		t.Fatalf("cwd output mismatch: %#v", result)
	}
	if _, err := service.Start(context.Background(), StartOptions{Command: "exit 0", Workdir: "missing-dir", Timeout: 5 * time.Second}); err == nil {
		t.Fatal("expected missing workdir error")
	} else {
		requireExecCode(t, err, "workdir_not_found")
	}
}

func TestExecTimeout(t *testing.T) {
	service := testService(t, nil)
	started := time.Now()
	result, err := service.Start(context.Background(), StartOptions{
		Command: sleepCommand(),
		Timeout: 300 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.TimedOut || result.Cancelled || result.TerminationReason != "timeout" || result.ExitCode != nil {
		t.Fatalf("unexpected timeout result: %#v", result)
	}
	if elapsed := time.Since(started); elapsed > 6*time.Second {
		t.Fatalf("timeout took too long: %s", elapsed)
	}
}

func TestExecCancel(t *testing.T) {
	service := testService(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(200 * time.Millisecond)
		cancel()
	}()
	result, err := service.Start(ctx, StartOptions{
		Command: sleepCommand(),
		Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Cancelled || result.TimedOut || result.TerminationReason != "cancel" || result.ExitCode != nil {
		t.Fatalf("unexpected cancel result: %#v", result)
	}
}

func treeCommand(pidFile string) string {
	if runtime.GOOS == "windows" {
		quoted := strings.ReplaceAll(pidFile, "'", "''")
		return fmt.Sprintf(`$p = Start-Process -FilePath powershell.exe -ArgumentList '-NoLogo','-NoProfile','-Command','Start-Sleep -Seconds 30' -PassThru; Set-Content -LiteralPath '%s' -Value $p.Id; Start-Sleep -Seconds 30`, quoted)
	}
	quoted := strings.ReplaceAll(pidFile, "'", `'\''`)
	return fmt.Sprintf("sleep 30 & echo $! > '%s'; wait", quoted)
}

func TestExecTimeoutKillsTree(t *testing.T) {
	service := testService(t, nil)
	pidFile := filepath.Join(service.cfg.Workspace, "child.pid")
	result, err := service.Start(context.Background(), StartOptions{
		Command: treeCommand(pidFile),
		Timeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.TimedOut {
		t.Fatalf("expected timeout: %#v", result)
	}
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("child pid file missing: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatalf("invalid child pid %q: %v", data, err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for processAlive(pid) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if processAlive(pid) {
		t.Fatalf("child process %d survived timeout", pid)
	}
}
func TestExecLargeOutputAndRead(t *testing.T) {
	service := testService(t, nil)
	result, err := service.Start(context.Background(), StartOptions{
		Command: largeCommand(60000),
		Timeout: 15 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.OutputBytes < 60000 || !result.Truncated {
		t.Fatalf("expected truncated large output: %#v", result)
	}
	if result.Binary || result.Encoding != "utf-8" {
		t.Fatalf("unexpected encoding: %#v", result)
	}
	page, err := service.Read(ReadOptions{OutputID: result.OutputID, OffsetBytes: 0, MaxBytes: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if page.TotalBytes != result.OutputBytes || page.ReturnedBytes != 1000 || !page.Truncated || page.Encoding != "utf-8" {
		t.Fatalf("unexpected page: %#v", page)
	}
	tailOffset := result.OutputBytes - 10
	tail, err := service.Read(ReadOptions{OutputID: result.OutputID, OffsetBytes: tailOffset, MaxBytes: 100})
	if err != nil {
		t.Fatal(err)
	}
	if tail.ReturnedBytes != 10 || tail.Truncated || tail.NextOffsetBytes != result.OutputBytes {
		t.Fatalf("unexpected tail: %#v", tail)
	}
	if _, err := service.Read(ReadOptions{OutputID: "0123456789abcdef0123456789abcdef"}); err == nil {
		t.Fatal("expected not_found")
	} else {
		requireExecCode(t, err, "not_found")
	}
	if _, err := service.Read(ReadOptions{OutputID: "../bad"}); err == nil {
		t.Fatal("expected invalid id")
	} else {
		requireExecCode(t, err, "invalid_arguments")
	}
}

func TestExecBinaryOutput(t *testing.T) {
	service := testService(t, nil)
	result, err := service.Start(context.Background(), StartOptions{
		Command: binaryCommand(),
		Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Binary || result.Encoding != "binary" || result.Output != "" || result.OutputBytes != 2 {
		t.Fatalf("unexpected binary result: %#v", result)
	}
	page, err := service.Read(ReadOptions{OutputID: result.OutputID, MaxBytes: 10})
	if err != nil {
		t.Fatal(err)
	}
	if !page.Binary || page.Encoding != "base64" || page.Content != "AEE=" {
		t.Fatalf("unexpected binary page: %#v", page)
	}
}

func TestExecConcurrencyLimit(t *testing.T) {
	service := testService(t, func(cfg *Config) { cfg.MaxConcurrency = 1 })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := service.Start(ctx, StartOptions{Command: sleepCommand(), Timeout: 10 * time.Second})
		done <- err
	}()
	deadline := time.Now().Add(2 * time.Second)
	for len(service.sem) == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if len(service.sem) == 0 {
		cancel()
		t.Fatal("first exec did not start")
	}
	_, err := service.Start(context.Background(), StartOptions{Command: "exit 0", Timeout: 5 * time.Second})
	requireExecCode(t, err, "concurrency_limit")
	var execErr *Error
	if !errors.As(err, &execErr) || !execErr.Retryable {
		t.Fatalf("expected retryable error: %v", err)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("first exec failed: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("first exec did not stop")
	}
}

func TestExecQuotaAndCleanup(t *testing.T) {
	service := testService(t, func(cfg *Config) { cfg.QuotaBytes = 10 })
	first, err := service.Start(context.Background(), StartOptions{Command: "echo hello", Timeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if first.OutputBytes == 0 {
		t.Fatal("expected output bytes")
	}
	_, err = service.Start(context.Background(), StartOptions{Command: "echo second", Timeout: 10 * time.Second})
	requireExecCode(t, err, "output_quota_exceeded")
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(first.OutputPath, old, old); err != nil {
		t.Fatal(err)
	}
	stats, err := service.Cleanup(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if stats.Files != 1 {
		t.Fatalf("unexpected cleanup stats: %#v", stats)
	}
	if _, err := service.Read(ReadOptions{OutputID: first.OutputID}); err == nil {
		t.Fatal("expected output to be cleaned")
	} else {
		requireExecCode(t, err, "not_found")
	}
	if _, err := service.Start(context.Background(), StartOptions{Command: "echo third", Timeout: 10 * time.Second}); err != nil {
		t.Fatalf("expected quota to be available after cleanup: %v", err)
	}
}

func TestExecHardQuotaDuringRun(t *testing.T) {
	service := testService(t, func(cfg *Config) { cfg.QuotaBytes = 5000 })
	_, err := service.Start(context.Background(), StartOptions{
		Command: largeCommand(200000),
		Timeout: 15 * time.Second,
	})
	requireExecCode(t, err, "output_quota_exceeded")
	if usage := service.outputs.Usage(); usage != 0 {
		t.Fatalf("expected usage to be released, got %d", usage)
	}
	entries, readErr := os.ReadDir(service.cfg.OutputDir)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("quota-failed output was not removed: %v", entries)
	}
}
func streamCommand() string {
	if runtime.GOOS == "windows" {
		return `Write-Output out-line; [Console]::Error.WriteLine("err-line")`
	}
	return "echo out-line; echo err-line >&2"
}

func TestExecSeparateStreams(t *testing.T) {
	service := testService(t, nil)
	result, err := service.Start(context.Background(), StartOptions{
		Command: streamCommand(),
		Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Stdout, "out-line") || strings.Contains(result.Stdout, "err-line") {
		t.Fatalf("unexpected stdout: %q", result.Stdout)
	}
	if !strings.Contains(result.Stderr, "err-line") || strings.Contains(result.Stderr, "out-line") {
		t.Fatalf("unexpected stderr: %q", result.Stderr)
	}
	if !strings.Contains(result.Output, "out-line") || !strings.Contains(result.Output, "err-line") {
		t.Fatalf("merged output missing lines: %q", result.Output)
	}
	if result.StdoutBytes <= 0 || result.StderrBytes <= 0 || result.StdoutBytes+result.StderrBytes != result.OutputBytes {
		t.Fatalf("unexpected byte counts: %#v", result)
	}
	if result.StdoutTruncated || result.StderrTruncated || result.StdoutBinary || result.StderrBinary {
		t.Fatalf("unexpected stream flags: %#v", result)
	}
}

func TestExecPerCommandOutputCap(t *testing.T) {
	service := testService(t, func(cfg *Config) { cfg.MaxOutputBytes = 5000 })
	_, err := service.Start(context.Background(), StartOptions{
		Command: largeCommand(200000),
		Timeout: 15 * time.Second,
	})
	requireExecCode(t, err, "output_too_large")
	if usage := service.outputs.Usage(); usage != 0 {
		t.Fatalf("expected usage release, got %d", usage)
	}
	entries, readErr := os.ReadDir(service.cfg.OutputDir)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("capped output was not removed: %v", entries)
	}
}
func TestExecEnvAndStdin(t *testing.T) {
	service := testService(t, func(cfg *Config) {
		cfg.Env = append(cfg.Env, "LAPTOP_MCP_TOKEN=secret-token", "BRIDGE_FILES_TOKEN=secret-files-token")
	})
	result, err := service.Start(context.Background(), StartOptions{
		Command: envCommand("TEST_BRIDGE_VALUE"),
		Timeout: 10 * time.Second,
		Env:     map[string]string{"TEST_BRIDGE_VALUE": "ok"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Output, "env=[ok]") {
		t.Fatalf("env override missing: %q", result.Output)
	}
	tokenResult, err := service.Start(context.Background(), StartOptions{
		Command: envCommand("LAPTOP_MCP_TOKEN"),
		Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(tokenResult.Output, "secret-token") || !strings.Contains(tokenResult.Output, "env=[]") {
		t.Fatalf("token leaked into shell: %q", tokenResult.Output)
	}
	_, err = service.Start(context.Background(), StartOptions{
		Command: "echo no",
		Timeout: 5 * time.Second,
		Env:     map[string]string{"LAPTOP_MCP_TOKEN": "x"},
	})
	requireExecCode(t, err, "invalid_arguments")
	stdin, err := service.Start(context.Background(), StartOptions{
		Command: stdinCommand(),
		Timeout: 10 * time.Second,
		Stdin:   "hello stdin",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdin.Output, "hello stdin") {
		t.Fatalf("stdin not forwarded: %q", stdin.Output)
	}
}

func TestExecCancelKillsTree(t *testing.T) {
	service := testService(t, nil)
	pidFile := filepath.Join(service.cfg.Workspace, "cancel-child.pid")
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(2 * time.Second)
		cancel()
	}()
	result, err := service.Start(ctx, StartOptions{
		Command: treeCommand(pidFile),
		Timeout: 30 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Cancelled || result.TerminationReason != "cancel" {
		t.Fatalf("expected cancellation: %#v", result)
	}
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("child pid file missing: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for processAlive(pid) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if processAlive(pid) {
		t.Fatalf("child process %d survived cancellation", pid)
	}
}

func TestExecExplicitShellEncoding(t *testing.T) {
	service := testService(t, nil)
	aliases := make([]string, 0, len(service.shells.Available))
	for alias := range service.shells.Available {
		aliases = append(aliases, alias)
	}
	sort.Strings(aliases)
	if len(aliases) == 0 {
		t.Fatal("no shells available")
	}
	for _, alias := range aliases {
		t.Run(alias, func(t *testing.T) {
			command := "printf '%s\\n' '中文'"
			switch alias {
			case "powershell", "pwsh":
				command = "Write-Output 中文"
			case "cmd":
				command = "echo 中文"
			}
			result, err := service.Start(context.Background(), StartOptions{
				Command:    command,
				ShellAlias: alias,
				Timeout:    15 * time.Second,
			})
			if err != nil {
				t.Fatalf("%s failed: %v", alias, err)
			}
			if result.Binary || result.Encoding != "utf-8" || !strings.Contains(result.Output, "中文") {
				t.Fatalf("%s output encoding mismatch: %#v", alias, result)
			}
		})
	}
}

func TestExecConcurrentOutputs(t *testing.T) {
	service := testService(t, nil)
	const workers = 4
	outputs := make([]string, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for index := 0; index < workers; index++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			result, err := service.Start(context.Background(), StartOptions{
				Command: fmt.Sprintf("echo job-%d", index),
				Timeout: 15 * time.Second,
			})
			if err != nil {
				errs[index] = err
				return
			}
			outputs[index] = result.Output
		}(index)
	}
	wg.Wait()
	for index := 0; index < workers; index++ {
		if errs[index] != nil {
			t.Fatalf("worker %d failed: %v", index, errs[index])
		}
		if !strings.Contains(outputs[index], fmt.Sprintf("job-%d", index)) {
			t.Fatalf("worker %d output mismatch: %q", index, outputs[index])
		}
		for other := 0; other < workers; other++ {
			if other != index && strings.Contains(outputs[index], fmt.Sprintf("job-%d", other)) {
				t.Fatalf("worker %d output contains worker %d: %q", index, other, outputs[index])
			}
		}
	}
}

func TestResolveWorkdirValidation(t *testing.T) {
	base := t.TempDir()
	if resolved, err := resolveWorkdir(base, ""); err != nil || resolved != base {
		t.Fatalf("empty workdir: %q %v", resolved, err)
	}
	sub := filepath.Join(base, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if resolved, err := resolveWorkdir(base, "sub"); err != nil || resolved != sub {
		t.Fatalf("relative workdir: %q %v", resolved, err)
	}
	if _, err := resolveWorkdir(base, "missing"); err == nil {
		t.Fatal("expected missing workdir error")
	} else {
		requireExecCode(t, err, "workdir_not_found")
	}
	file := filepath.Join(base, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveWorkdir(base, "file.txt"); err == nil {
		t.Fatal("expected not-a-directory error")
	} else {
		requireExecCode(t, err, "workdir_not_directory")
	}
	if _, err := resolveWorkdir(base, "bad\x00path"); err == nil {
		t.Fatal("expected NUL error")
	} else {
		requireExecCode(t, err, "invalid_arguments")
	}
	if runtime.GOOS == "windows" {
		if _, err := resolveWorkdir(base, "C:foo"); err == nil {
			t.Fatal("expected drive-relative error")
		} else {
			requireExecCode(t, err, "invalid_arguments")
		}
	}
}
func TestExecValidation(t *testing.T) {
	service := testService(t, nil)
	cases := []struct {
		name    string
		options StartOptions
		code    string
	}{
		{"empty command", StartOptions{Command: "  ", Timeout: time.Second}, "invalid_arguments"},
		{"bad timeout", StartOptions{Command: "exit 0", Timeout: 2 * time.Hour}, "invalid_timeout"},
		{"bad shell", StartOptions{Command: "exit 0", Timeout: time.Second, ShellAlias: "not-a-shell"}, "invalid_shell"},
		{"bad stdin", StartOptions{Command: "exit 0", Timeout: time.Second, Stdin: string([]byte{0})}, "invalid_arguments"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := service.Start(context.Background(), tc.options)
			requireExecCode(t, err, tc.code)
		})
	}
}
