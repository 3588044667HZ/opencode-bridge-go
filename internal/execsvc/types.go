package execsvc

import "time"

const (
	DefaultRetention      = 24 * time.Hour
	DefaultQuotaBytes     = int64(1024 * 1024 * 1024)
	DefaultMaxConcurrency = 8
	DefaultInlineBytes    = 51200
	DefaultInlineLines    = 2000
	DefaultMaxOutputBytes = int64(256 * 1024 * 1024)
	DefaultReadBytes      = 65536
	MaxReadBytes          = 1024 * 1024
	MaxStdinBytes         = 1024 * 1024
	MaxEnvEntries         = 256
	MaxEnvBytes           = 64 * 1024
	KillGrace             = 2 * time.Second
)

type Config struct {
	Workspace      string
	ShellAlias     string
	Env            []string
	OutputDir      string
	Retention      time.Duration
	QuotaBytes     int64
	MaxConcurrency int
	InlineMaxBytes int
	InlineMaxLines int
	MaxOutputBytes int64
}

func DefaultConfig() Config {
	return Config{
		Retention:      DefaultRetention,
		QuotaBytes:     DefaultQuotaBytes,
		MaxConcurrency: DefaultMaxConcurrency,
		InlineMaxBytes: DefaultInlineBytes,
		InlineMaxLines: DefaultInlineLines,
		MaxOutputBytes: DefaultMaxOutputBytes,
	}
}

type StartOptions struct {
	Command    string
	Workdir    string
	Timeout    time.Duration
	ShellAlias string
	Env        map[string]string
	Stdin      string
}

type Result struct {
	ExitCode          *int    `json:"exitCode"`
	Signal            *string `json:"signal"`
	TerminationReason string  `json:"terminationReason"`
	TimedOut          bool    `json:"timedOut"`
	Cancelled         bool    `json:"cancelled"`
	DurationMs        int64   `json:"durationMs"`
	Cwd               string  `json:"cwd"`
	Shell             string  `json:"shell"`
	Output            string  `json:"output"`
	Stdout            string  `json:"stdout"`
	Stderr            string  `json:"stderr"`
	OutputBytes       int64   `json:"outputBytes"`
	StdoutBytes       int64   `json:"stdoutBytes"`
	StderrBytes       int64   `json:"stderrBytes"`
	StdoutTruncated   bool    `json:"stdoutTruncated"`
	StderrTruncated   bool    `json:"stderrTruncated"`
	StdoutBinary      bool    `json:"stdoutBinary"`
	StderrBinary      bool    `json:"stderrBinary"`
	ReturnedBytes     int     `json:"returnedBytes"`
	Truncated         bool    `json:"truncated"`
	Binary            bool    `json:"binary"`
	Encoding          string  `json:"encoding"`
	OutputID          string  `json:"outputId"`
	OutputPath        string  `json:"outputPath"`
}

type ReadOptions struct {
	OutputID    string
	OffsetBytes int64
	MaxBytes    int
}

type ReadResult struct {
	OutputID        string `json:"outputId"`
	OffsetBytes     int64  `json:"offsetBytes"`
	NextOffsetBytes int64  `json:"nextOffsetBytes"`
	MaxBytes        int    `json:"maxBytes"`
	TotalBytes      int64  `json:"totalBytes"`
	ReturnedBytes   int    `json:"returnedBytes"`
	Truncated       bool   `json:"truncated"`
	Binary          bool   `json:"binary"`
	Encoding        string `json:"encoding"`
	Content         string `json:"content"`
}

type CleanupStats struct {
	Files int
	Bytes int64
}
