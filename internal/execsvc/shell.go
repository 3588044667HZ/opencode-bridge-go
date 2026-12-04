package execsvc

import "go-bridge/internal/process"

func execShellArgs(shell process.Shell, command string) []string {
	switch shell.Alias {
	case "powershell", "pwsh":
		prefix := `try { $bridgeUtf8 = New-Object System.Text.UTF8Encoding $false; ` +
			`[Console]::InputEncoding = $bridgeUtf8; [Console]::OutputEncoding = $bridgeUtf8; ` +
			`$OutputEncoding = $bridgeUtf8 } catch {}; `
		return []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", prefix + command}
	case "cmd":
		return []string{"/d", "/s", "/c", "chcp 65001 >NUL & " + command}
	case "fish":
		return []string{"-c", command}
	case "bash", "zsh", "sh", "git-bash":
		return []string{"-c", command}
	default:
		return []string{"-c", command}
	}
}
