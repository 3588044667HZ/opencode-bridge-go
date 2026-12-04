package execsvc

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func isWindowsDriveRelative(value string) bool {
	if len(value) < 2 || value[1] != ':' {
		return false
	}
	if !((value[0] >= 'a' && value[0] <= 'z') || (value[0] >= 'A' && value[0] <= 'Z')) {
		return false
	}
	return len(value) == 2 || (value[2] != '\\' && value[2] != '/')
}

func resolveWorkdir(base, value string) (string, error) {
	if strings.ContainsRune(value, 0) {
		return "", NewError("invalid_arguments", "workdir must not contain NUL")
	}
	if strings.TrimSpace(value) == "" {
		return base, nil
	}
	if runtime.GOOS == "windows" && isWindowsDriveRelative(value) {
		return "", NewError("invalid_arguments", "drive-relative workdir is not allowed: %s", value)
	}
	target := value
	if !filepath.IsAbs(target) {
		target = filepath.Join(base, target)
	}
	absolute, err := filepath.Abs(target)
	if err != nil {
		return "", NewError("workdir_not_found", "cannot resolve workdir %q: %v", value, err)
	}
	info, err := os.Stat(absolute)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", NewError("workdir_not_found", "workdir does not exist: %s", absolute)
		}
		return "", NewError("workdir_not_found", "cannot stat workdir %s: %v", absolute, err)
	}
	if !info.IsDir() {
		return "", NewError("workdir_not_directory", "workdir is not a directory: %s", absolute)
	}
	return absolute, nil
}
