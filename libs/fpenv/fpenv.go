// Package fpenv reads FORGE_PAGES_* environment variables, from the process or from an injected
// environment (in-process CLI calls in tests).
package fpenv

import "os"

// Lookup is os.LookupEnv.
func Lookup(key string) (string, bool) { return os.LookupEnv(key) }

// Getenv reads key from getenv, or from the process environment when getenv is nil.
func Getenv(getenv func(string) string, key string) string {
	if getenv == nil {
		return os.Getenv(key)
	}
	return getenv(key)
}
