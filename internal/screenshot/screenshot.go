package screenshot

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"go-bridge/internal/envutil"
	"go-bridge/internal/procutil"
)

const (
	MaxInlineBytes = 4 * 1024 * 1024
	Retention      = 7 * 24 * time.Hour
	MaxWidth       = 1600
	JPEGQuality    = 80
)

const (
	platformWindows = "windows"
	platformDarwin  = "darwin"
	platformLinux   = "linux"
)

//go:embed capture-screenshot.ps1
var powerShellScript string

type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func NewError(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

type Capability struct {
	Available         bool    `json:"available"`
	ConfiguredBackend string  `json:"configuredBackend"`
	DetectedBackend   *string `json:"detectedBackend"`
	Reason            *string `json:"reason"`
}

type VirtualScreen struct {
	Left   int `json:"left"`
	Top    int `json:"top"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

type CaptureResult struct {
	Path          string         `json:"path"`
	Width         int            `json:"width"`
	Height        int            `json:"height"`
	Bytes         int64          `json:"bytes"`
	Inlined       bool           `json:"inline"`
	MIMEType      string         `json:"mimeType"`
	Backend       string         `json:"backend"`
	Hostname      string         `json:"hostname"`
	Platform      string         `json:"platform"`
	Arch          string         `json:"arch"`
	CapturedAt    string         `json:"capturedAt"`
	SessionID     *int           `json:"sessionId,omitempty"`
	Interactive   *bool          `json:"interactive,omitempty"`
	VirtualScreen *VirtualScreen `json:"virtualScreen,omitempty"`
	Note          string         `json:"note,omitempty"`
	Inline        []byte         `json:"-"`
}

type CleanupStats struct {
	Files int
	Bytes int64
}

type Service struct {
	dir            string
	configured     string
	backend        string
	reason         string
	powerShellPath string
	scriptPath     string
	env            []string
}

type captureMeta struct {
	Width         int            `json:"width"`
	Height        int            `json:"height"`
	SessionID     *int           `json:"sessionId"`
	Interactive   *bool          `json:"interactive"`
	VirtualScreen *VirtualScreen `json:"virtualScreen"`
}

func New(dir, configured string) (*Service, error) {
	return NewWithEnv(dir, configured, nil)
}

func NewWithEnv(dir, configured string, env []string) (*Service, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, NewError("io_error", "cannot resolve screenshots directory: %v", err)
	}
	abs = filepath.Clean(abs)
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, NewError("io_error", "cannot create screenshots directory: %v", err)
	}
	configured = strings.ToLower(strings.TrimSpace(configured))
	if configured == "" {
		configured = "auto"
	}
	backend, reason, powerShellPath := detect(configured, env)
	if backend == "" && reason == "" {
		reason = "screenshot is not available"
	}
	return &Service{
		dir:            abs,
		configured:     configured,
		backend:        backend,
		reason:         reason,
		powerShellPath: powerShellPath,
		scriptPath:     filepath.Join(abs, ".capture-screenshot.ps1"),
		env:            env,
	}, nil
}

func (s *Service) commandEnv() []string {
	return envutil.Clean(serviceEnv(s.env))
}

func (s *Service) Capability() Capability {
	capability := Capability{
		Available:         s.backend != "",
		ConfiguredBackend: s.configured,
	}
	if s.backend != "" {
		backend := s.backend
		capability.DetectedBackend = &backend
	}
	if s.reason != "" {
		reason := s.reason
		capability.Reason = &reason
	}
	return capability
}

func (s *Service) Capture(ctx context.Context) (*CaptureResult, error) {
	if s.backend == "" {
		return nil, NewError("screenshot_unavailable", "%s", s.reason)
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return nil, NewError("screenshot_error", "cannot create screenshots directory: %v", err)
	}
	name, err := newCaptureName(extension())
	if err != nil {
		return nil, err
	}
	path := filepath.Join(s.dir, name)
	backend := s.backend
	meta, err := s.captureWith(ctx, backend, path)
	if err != nil && backend == "ffmpeg" && s.configured == "auto" && s.powerShellPath != "" {
		_ = os.Remove(path)
		backend = "powershell"
		meta, err = s.captureWith(ctx, backend, path)
	}
	if err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	result, err := buildCaptureResult(path, backend, meta)
	if err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	return result, nil
}

func (s *Service) Cleanup(now time.Time) (CleanupStats, error) {
	var stats CleanupStats
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return stats, NewError("io_error", "cannot read screenshots directory: %v", err)
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "screenshot-") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		if now.Sub(info.ModTime()) <= Retention {
			continue
		}
		path := filepath.Join(s.dir, entry.Name())
		if os.Remove(path) == nil {
			stats.Files++
			stats.Bytes += info.Size()
		}
	}
	return stats, nil
}

func (s *Service) captureWith(ctx context.Context, backend, path string) (*captureMeta, error) {
	lookup := envutil.NewLookup(serviceEnv(s.env))
	switch backend {
	case "ffmpeg":
		executable := lookup.LookPath("ffmpeg")
		if executable == "" {
			return nil, NewError("screenshot_error", "ffmpeg is not available")
		}
		args := []string{
			"-hide_banner",
			"-loglevel", "error",
			"-f", "gdigrab",
			"-framerate", "1",
			"-i", "desktop",
			"-frames:v", "1",
			"-vf", fmt.Sprintf("scale='min(%d,iw)':-2", MaxWidth),
			"-q:v", "3",
			"-y",
			path,
		}
		if _, err := runCommand(ctx, executable, args, s.commandEnv(), false); err != nil {
			return nil, err
		}
		return nil, verifyCapture(path)
	case "powershell":
		if s.powerShellPath == "" {
			return nil, NewError("screenshot_error", "powershell is not available")
		}
		scriptPath := s.scriptPath
		if scriptPath == "" {
			scriptPath = filepath.Join(s.dir, ".capture-screenshot.ps1")
		}
		if err := os.WriteFile(scriptPath, []byte(powerShellScript), 0o644); err != nil {
			return nil, NewError("screenshot_error", "cannot write screenshot helper: %v", err)
		}
		args := []string{
			"-NoLogo",
			"-NoProfile",
			"-NonInteractive",
			"-ExecutionPolicy", "Bypass",
			"-File", scriptPath,
			"-OutFile", path,
			"-MaxWidth", fmt.Sprintf("%d", MaxWidth),
			"-Quality", fmt.Sprintf("%d", JPEGQuality),
		}
		output, err := runCommand(ctx, s.powerShellPath, args, s.commandEnv(), true)
		if err != nil {
			return nil, err
		}
		if err := verifyCapture(path); err != nil {
			return nil, err
		}
		var meta captureMeta
		if start, end := bytes.IndexByte(output, '{'), bytes.LastIndexByte(output, '}'); start >= 0 && end > start {
			_ = json.Unmarshal(output[start:end+1], &meta)
		}
		return &meta, nil
	case "screencapture":
		executable := lookup.LookPath("screencapture")
		if executable == "" {
			return nil, NewError("screenshot_error", "screencapture is not available")
		}
		if _, err := runCommand(ctx, executable, []string{"-x", "-t", "jpg", path}, s.commandEnv(), false); err != nil {
			return nil, err
		}
		if sips := lookup.LookPath("sips"); sips != "" {
			_, _ = runCommand(ctx, sips, []string{"-Z", fmt.Sprintf("%d", MaxWidth), path}, s.commandEnv(), false)
		}
		return nil, verifyCapture(path)
	case "grim":
		executable := lookup.LookPath("grim")
		if executable == "" {
			return nil, NewError("screenshot_error", "grim is not available")
		}
		if _, err := runCommand(ctx, executable, []string{path}, s.commandEnv(), false); err != nil {
			return nil, err
		}
		return nil, verifyCapture(path)
	case "scrot":
		executable := lookup.LookPath("scrot")
		if executable == "" {
			return nil, NewError("screenshot_error", "scrot is not available")
		}
		if _, err := runCommand(ctx, executable, []string{"-o", path}, s.commandEnv(), false); err != nil {
			return nil, err
		}
		return nil, verifyCapture(path)
	case "maim":
		executable := lookup.LookPath("maim")
		if executable == "" {
			return nil, NewError("screenshot_error", "maim is not available")
		}
		if _, err := runCommand(ctx, executable, []string{path}, s.commandEnv(), false); err != nil {
			return nil, err
		}
		return nil, verifyCapture(path)
	case "gnome-screenshot":
		executable := lookup.LookPath("gnome-screenshot")
		if executable == "" {
			return nil, NewError("screenshot_error", "gnome-screenshot is not available")
		}
		if _, err := runCommand(ctx, executable, []string{"-f", path}, s.commandEnv(), false); err != nil {
			return nil, err
		}
		return nil, verifyCapture(path)
	case "import":
		executable := lookup.LookPath("import")
		if executable == "" {
			return nil, NewError("screenshot_error", "import is not available")
		}
		if _, err := runCommand(ctx, executable, []string{"-window", "root", path}, s.commandEnv(), false); err != nil {
			return nil, err
		}
		return nil, verifyCapture(path)
	default:
		return nil, NewError("screenshot_unavailable", "screenshot backend is not available")
	}
}

func runCommand(ctx context.Context, executable string, args []string, env []string, captureStdout bool) ([]byte, error) {
	operationCtx, cancel := operationContext(ctx)
	defer cancel()
	command := exec.CommandContext(operationCtx, executable, args...)
	command.Env = env
	var output bytes.Buffer
	if captureStdout {
		command.Stdout = &output
	} else {
		command.Stdout = io.Discard
	}
	command.Stderr = io.Discard
	procutil.Prepare(command)
	if err := command.Run(); err != nil {
		if operationCtx.Err() != nil {
			return nil, NewError("screenshot_error", "screenshot command timed out")
		}
		return nil, NewError("screenshot_error", "screenshot command failed")
	}
	return output.Bytes(), nil
}

func verifyCapture(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return NewError("screenshot_error", "screenshot was not created")
	}
	if !info.Mode().IsRegular() {
		return NewError("screenshot_error", "screenshot is not a regular file")
	}
	if info.Size() == 0 {
		return NewError("screenshot_error", "screenshot is empty")
	}
	return nil
}

func buildCaptureResult(path, backend string, meta *captureMeta) (*CaptureResult, error) {
	if err := verifyCapture(path); err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, NewError("screenshot_error", "cannot stat screenshot")
	}
	width, height := imageSize(path)
	if meta != nil {
		if meta.Width > 0 {
			width = meta.Width
		}
		if meta.Height > 0 {
			height = meta.Height
		}
	}
	hostname, _ := os.Hostname()
	result := &CaptureResult{
		Path:       path,
		Width:      width,
		Height:     height,
		Bytes:      info.Size(),
		MIMEType:   mimeType(path),
		Backend:    backend,
		Hostname:   hostname,
		Platform:   platformName(),
		Arch:       archName(),
		CapturedAt: time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
	}
	if meta != nil {
		result.SessionID = meta.SessionID
		result.Interactive = meta.Interactive
		result.VirtualScreen = meta.VirtualScreen
	}
	if info.Size() <= MaxInlineBytes {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, NewError("screenshot_error", "cannot read screenshot")
		}
		result.Inlined = true
		result.Inline = data
	} else {
		result.Note = "Screenshot saved on the bridge but too large to inline. Download it from the bridge data/screenshots directory."
	}
	return result, nil
}

func imageSize(path string) (int, int) {
	file, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer file.Close()
	config, _, err := image.DecodeConfig(file)
	if err != nil {
		return 0, 0
	}
	return config.Width, config.Height
}

func newCaptureName(ext string) (string, error) {
	var suffix [4]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "", NewError("screenshot_error", "cannot generate screenshot name")
	}
	return fmt.Sprintf("screenshot-%s-%s.%s", time.Now().Format("20060102-150405"), hex.EncodeToString(suffix[:]), ext), nil
}

func extension() string {
	if runtime.GOOS == platformWindows || runtime.GOOS == platformDarwin {
		return "jpg"
	}
	return "png"
}

func mimeType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	default:
		return "image/png"
	}
}

func platformName() string {
	if runtime.GOOS == platformWindows {
		return "win32"
	}
	return runtime.GOOS
}

func archName() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x64"
	case "386":
		return "ia32"
	default:
		return runtime.GOARCH
	}
}

func operationContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Deadline(); ok {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, 30*time.Second)
}
