package config

import (
	"os"
	"strings"
)

func legacyEnvKey(key string) (string, bool) {
	suffix, ok := strings.CutPrefix(key, "FORGE_PAGES_")
	return "GIT_PAGES_" + suffix, ok
}

func lookupEnv(key string) (string, bool) {
	if value, ok := os.LookupEnv(key); ok {
		return value, true
	}
	if legacy, ok := legacyEnvKey(key); ok {
		return os.LookupEnv(legacy)
	}
	return "", false
}

// Getenv reads Forge Pages options, accepting their old names as a fallback.
// A custom getenv supplies an alternate environment for in-process CLI calls.
func Getenv(getenv func(string) string, key string) string {
	if getenv == nil {
		value, _ := lookupEnv(key)
		return value
	}
	if value := getenv(key); value != "" {
		return value
	}
	if legacy, ok := legacyEnvKey(key); ok {
		return getenv(legacy)
	}
	return ""
}
