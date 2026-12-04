package execsvc

import (
	"runtime"
	"sort"
	"strings"

	"go-bridge/internal/envutil"
)

type environmentEntry struct {
	name  string
	value string
}

func buildEnvironment(base []string, overrides map[string]string) ([]string, error) {
	if len(overrides) > MaxEnvEntries {
		return nil, NewError("invalid_arguments", "env has more than %d entries", MaxEnvEntries)
	}
	windows := runtime.GOOS == "windows"
	canonical := func(name string) string {
		if windows {
			return strings.ToUpper(name)
		}
		return name
	}
	entries := make(map[string]environmentEntry)
	for _, item := range envutil.Clean(base) {
		name, value, ok := strings.Cut(item, "=")
		if !ok || name == "" {
			continue
		}
		entries[canonical(name)] = environmentEntry{name: name, value: value}
	}
	overrideBytes := 0
	for name, value := range overrides {
		if name == "" || strings.ContainsAny(name, "=\x00") {
			return nil, NewError("invalid_arguments", "env variable names must be non-empty and must not contain '=' or NUL")
		}
		if strings.ContainsRune(value, 0) {
			return nil, NewError("invalid_arguments", "env value for %s must not contain NUL", name)
		}
		if envutil.IsBlocked(name) {
			return nil, NewError("invalid_arguments", "env must not override protected variable %s", name)
		}
		overrideBytes += len(name) + 1 + len(value) + 1
		if overrideBytes > MaxEnvBytes {
			return nil, NewError("invalid_arguments", "env exceeds the %d byte limit", MaxEnvBytes)
		}
		entries[canonical(name)] = environmentEntry{name: name, value: value}
	}
	keys := make([]string, 0, len(entries))
	for key := range entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]string, 0, len(keys))
	for _, key := range keys {
		entry := entries[key]
		result = append(result, entry.name+"="+entry.value)
	}
	return result, nil
}
