package execsvc

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"go-bridge/internal/process"
)

type Service struct {
	cfg          Config
	shells       process.ShellSet
	defaultShell process.Shell
	outputs      *outputStore
	sem          chan struct{}
	stopCtx      context.Context
	stopCancel   context.CancelFunc
	mu           sync.Mutex
	closed       bool
	wg           sync.WaitGroup
}

func New(cfg Config) (*Service, error) {
	defaults := DefaultConfig()
	if cfg.Retention <= 0 {
		cfg.Retention = defaults.Retention
	}
	if cfg.QuotaBytes <= 0 {
		cfg.QuotaBytes = defaults.QuotaBytes
	}
	if cfg.MaxConcurrency <= 0 {
		cfg.MaxConcurrency = defaults.MaxConcurrency
	}
	if cfg.InlineMaxBytes <= 0 {
		cfg.InlineMaxBytes = defaults.InlineMaxBytes
	}
	if cfg.InlineMaxLines <= 0 {
		cfg.InlineMaxLines = defaults.InlineMaxLines
	}
	if cfg.MaxOutputBytes <= 0 {
		cfg.MaxOutputBytes = defaults.MaxOutputBytes
	}
	if strings.TrimSpace(cfg.Workspace) == "" {
		return nil, NewError("invalid_config", "workspace is required")
	}
	return newService(cfg)
}

func newService(cfg Config) (*Service, error) {
	absoluteWorkspace, err := absDir(cfg.Workspace, "workspace")
	if err != nil {
		return nil, err
	}
	cfg.Workspace = absoluteWorkspace
	env := cfg.Env
	if env == nil {
		env = os.Environ()
	}
	cfg.Env = env
	shells, err := process.DetectShellsWithEnv(env)
	if err != nil {
		return nil, NewError("invalid_shell", "%s", errorMessage(err))
	}
	shell, err := process.ResolveShell(cfg.ShellAlias, shells)
	if err != nil {
		return nil, NewError("invalid_shell", "%s", errorMessage(err))
	}
	outputs, err := newOutputStore(cfg.OutputDir, cfg.QuotaBytes, cfg.Retention)
	if err != nil {
		return nil, err
	}
	stopCtx, stopCancel := context.WithCancel(context.Background())
	return &Service{
		cfg:          cfg,
		shells:       shells,
		defaultShell: shell,
		outputs:      outputs,
		sem:          make(chan struct{}, cfg.MaxConcurrency),
		stopCtx:      stopCtx,
		stopCancel:   stopCancel,
	}, nil
}

func (s *Service) Start(ctx context.Context, opts StartOptions) (*Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := validateCommand(opts.Command); err != nil {
		return nil, err
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	if timeout < time.Millisecond || timeout > time.Hour {
		return nil, NewError("invalid_timeout", "timeout must be between 1ms and 3600000ms")
	}
	workdir, err := resolveWorkdir(s.cfg.Workspace, opts.Workdir)
	if err != nil {
		return nil, err
	}
	shell, err := s.resolveShell(opts.ShellAlias)
	if err != nil {
		return nil, err
	}
	env, err := buildEnvironment(s.cfg.Env, opts.Env)
	if err != nil {
		return nil, err
	}
	if err := validateStdin(opts.Stdin); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, NewError("cancelled", "exec was cancelled before start")
	}

	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return nil, NewError("process_backend_unavailable", "exec service is closed")
	}
	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	default:
		return nil, NewRetryableError("concurrency_limit", "exec concurrency limit of %d reached", s.cfg.MaxConcurrency)
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, NewError("process_backend_unavailable", "exec service is closed")
	}
	s.wg.Add(1)
	s.mu.Unlock()
	defer s.wg.Done()

	output, err := s.outputs.Create()
	if err != nil {
		return nil, err
	}
	cleanupFailure := func() {
		s.outputs.Remove(output)
	}

	started := time.Now()
	stdoutRead, stdoutWrite, err := os.Pipe()
	if err != nil {
		cleanupFailure()
		return nil, NewError("spawn_failed", "cannot create stdout pipe: %v", err)
	}
	stderrRead, stderrWrite, err := os.Pipe()
	if err != nil {
		_ = stdoutRead.Close()
		_ = stdoutWrite.Close()
		cleanupFailure()
		return nil, NewError("spawn_failed", "cannot create stderr pipe: %v", err)
	}
	cmd := exec.Command(shell.Path, execShellArgs(shell, opts.Command)...)
	cmd.Dir = workdir
	cmd.Env = env
	cmd.Stdout = stdoutWrite
	cmd.Stderr = stderrWrite
	var stdinPipe io.WriteCloser
	if opts.Stdin != "" {
		stdinPipe, err = cmd.StdinPipe()
		if err != nil {
			_ = stdoutRead.Close()
			_ = stdoutWrite.Close()
			_ = stderrRead.Close()
			_ = stderrWrite.Close()
			cleanupFailure()
			return nil, NewError("spawn_failed", "cannot create stdin pipe: %v", err)
		}
	}
	tree, err := startTree(cmd)
	if err != nil {
		if stdinPipe != nil {
			_ = stdinPipe.Close()
		}
		_ = stdoutRead.Close()
		_ = stdoutWrite.Close()
		_ = stderrRead.Close()
		_ = stderrWrite.Close()
		cleanupFailure()
		return nil, NewError("spawn_failed", "cannot start shell: %v", err)
	}
	_ = stdoutWrite.Close()
	_ = stderrWrite.Close()
	limitCh := make(chan struct{}, 1)
	writer := newQuotaWriter(output.File, s.outputs, s.cfg.MaxOutputBytes, func() {
		select {
		case limitCh <- struct{}{}:
		default:
		}
	})
	stdoutCapture := newStreamPreview(s.cfg.InlineMaxBytes, s.cfg.InlineMaxLines)
	stderrCapture := newStreamPreview(s.cfg.InlineMaxBytes, s.cfg.InlineMaxLines)
	stdoutWriter := &captureWriter{base: writer, preview: stdoutCapture}
	stderrWriter := &captureWriter{base: writer, preview: stderrCapture}
	var copyWG sync.WaitGroup
	var copyErr error
	var copyMu sync.Mutex
	copyPipe := func(reader *os.File, target io.Writer) {
		defer copyWG.Done()
		defer reader.Close()
		if _, err := io.Copy(target, reader); err != nil {
			copyMu.Lock()
			if copyErr == nil {
				copyErr = err
			}
			copyMu.Unlock()
		}
	}
	copyWG.Add(2)
	go copyPipe(stdoutRead, stdoutWriter)
	go copyPipe(stderrRead, stderrWriter)
	if stdinPipe != nil {
		go func() {
			_, _ = io.WriteString(stdinPipe, opts.Stdin)
			_ = stdinPipe.Close()
		}()
	}

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	stopAfter := context.AfterFunc(s.stopCtx, cancel)
	defer stopAfter()

	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()
	var waitErr error
	timedOut := false
	cancelled := false
	quotaExceeded := false
	select {
	case waitErr = <-waitCh:
	case <-limitCh:
		quotaExceeded = true
		tree.terminate(KillGrace)
		waitErr = <-waitCh
	case <-runCtx.Done():
		select {
		case waitErr = <-waitCh:
		default:
			if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
				timedOut = true
			} else {
				cancelled = true
			}
			tree.terminate(KillGrace)
			waitErr = <-waitCh
		}
	}
	tree.close()
	if stdinPipe != nil {
		_ = stdinPipe.Close()
	}
	copyWG.Wait()
	if limitErr := writer.LimitError(); limitErr != nil {
		cleanupFailure()
		return nil, limitErr
	}
	if quotaExceeded {
		cleanupFailure()
		return nil, NewRetryableError("output_quota_exceeded", "exec output exceeded the configured quota")
	}
	copyMu.Lock()
	errCopy := copyErr
	copyMu.Unlock()
	if errCopy == nil {
		errCopy = writer.Err()
	}
	if errCopy != nil {
		cleanupFailure()
		return nil, NewError("output_unavailable", "cannot capture process output: %v", errCopy)
	}
	if err := output.File.Sync(); err != nil {
		cleanupFailure()
		return nil, NewError("output_unavailable", "cannot flush output file: %v", err)
	}
	if err := output.File.Close(); err != nil {
		cleanupFailure()
		return nil, NewError("output_unavailable", "cannot close output file: %v", err)
	}
	output.File = nil
	if waitErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(waitErr, &exitErr) {
			cleanupFailure()
			return nil, NewError("process_backend_unavailable", "cannot wait for process: %v", waitErr)
		}
	}
	text, total, truncated, binary, err := buildPreview(output.Path, s.cfg.InlineMaxBytes, s.cfg.InlineMaxLines)
	if err != nil {
		cleanupFailure()
		return nil, err
	}
	stdoutText, stdoutBytes, stdoutTruncated, stdoutBinary := stdoutCapture.Finish()
	stderrText, stderrBytes, stderrTruncated, stderrBinary := stderrCapture.Finish()
	exitCode, signal := processExitStatus(cmd.ProcessState)
	if timedOut || cancelled {
		exitCode = nil
	}
	reason := "exit"
	switch {
	case timedOut:
		reason = "timeout"
	case cancelled:
		reason = "cancel"
	case signal != nil:
		reason = "signal"
	}
	encoding := "utf-8"
	if binary {
		encoding = "binary"
	}
	return &Result{
		ExitCode:          exitCode,
		Signal:            signal,
		TerminationReason: reason,
		TimedOut:          timedOut,
		Cancelled:         cancelled,
		DurationMs:        time.Since(started).Milliseconds(),
		Cwd:               workdir,
		Shell:             shell.Path,
		Output:            text,
		Stdout:            stdoutText,
		Stderr:            stderrText,
		OutputBytes:       total,
		StdoutBytes:       stdoutBytes,
		StderrBytes:       stderrBytes,
		StdoutTruncated:   stdoutTruncated,
		StderrTruncated:   stderrTruncated,
		StdoutBinary:      stdoutBinary,
		StderrBinary:      stderrBinary,
		ReturnedBytes:     len(text),
		Truncated:         truncated,
		Binary:            binary,
		Encoding:          encoding,
		OutputID:          output.ID,
		OutputPath:        output.Path,
	}, nil
}

func (s *Service) Read(opts ReadOptions) (*ReadResult, error) {
	if opts.OffsetBytes < 0 {
		return nil, NewError("invalid_arguments", "offsetBytes must be greater than or equal to 0")
	}
	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultReadBytes
	}
	if maxBytes < 1 || maxBytes > MaxReadBytes {
		return nil, NewError("invalid_arguments", "maxBytes must be between 1 and %d", MaxReadBytes)
	}
	file, total, err := s.outputs.Open(opts.OutputID)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	result := &ReadResult{
		OutputID:        opts.OutputID,
		OffsetBytes:     opts.OffsetBytes,
		MaxBytes:        maxBytes,
		TotalBytes:      total,
		Encoding:        "utf-8",
		NextOffsetBytes: opts.OffsetBytes,
	}
	if opts.OffsetBytes >= total {
		result.NextOffsetBytes = total
		return result, nil
	}
	length := int64(maxBytes)
	if remaining := total - opts.OffsetBytes; remaining < length {
		length = remaining
	}
	buffer := make([]byte, length)
	read, readErr := file.ReadAt(buffer, opts.OffsetBytes)
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return nil, NewError("output_unavailable", "cannot read output: %v", readErr)
	}
	buffer = buffer[:read]
	result.ReturnedBytes = read
	result.NextOffsetBytes = opts.OffsetBytes + int64(read)
	result.Truncated = result.NextOffsetBytes < total
	if len(buffer) > 0 && (bytes.IndexByte(buffer, 0) >= 0 || !utf8.Valid(buffer)) {
		result.Binary = true
		result.Encoding = "base64"
		result.Content = base64.StdEncoding.EncodeToString(buffer)
		return result, nil
	}
	result.Content = string(buffer)
	return result, nil
}

func (s *Service) Cleanup(now time.Time) (CleanupStats, error) {
	return s.outputs.Cleanup(now)
}

func (s *Service) Closed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (s *Service) Close(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.stopCancel()
	s.mu.Unlock()
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return NewError("process_backend_unavailable", "timed out stopping exec service")
	}
}

func (s *Service) resolveShell(alias string) (process.Shell, error) {
	if strings.TrimSpace(alias) == "" {
		return s.defaultShell, nil
	}
	shell, err := process.ResolveShell(alias, s.shells)
	if err != nil {
		return process.Shell{}, NewError("invalid_shell", "%s", errorMessage(err))
	}
	return shell, nil
}

func validateCommand(command string) error {
	if strings.TrimSpace(command) == "" {
		return NewError("invalid_arguments", "command must be a non-empty string")
	}
	if strings.ContainsRune(command, 0) {
		return NewError("invalid_arguments", "command must not contain NUL")
	}
	return nil
}

func validateStdin(value string) error {
	if len(value) > MaxStdinBytes {
		return NewError("invalid_arguments", "stdin exceeds the %d byte limit", MaxStdinBytes)
	}
	if strings.ContainsRune(value, 0) {
		return NewError("invalid_arguments", "stdin must not contain NUL")
	}
	return nil
}

func absDir(path, label string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", NewError("invalid_config", "cannot resolve %s: %v", label, err)
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return "", NewError("invalid_config", "cannot create %s: %v", label, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", NewError("invalid_config", "cannot stat %s: %v", label, err)
	}
	if !info.IsDir() {
		return "", NewError("invalid_config", "%s is not a directory: %s", label, abs)
	}
	return abs, nil
}

func errorMessage(err error) string {
	if err == nil {
		return "unknown error"
	}
	return err.Error()
}
