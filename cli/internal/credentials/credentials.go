// Package credentials stores login sessions in $XDG_CONFIG_HOME/forge-pages/credentials.json
// (default ~/.config; mode 0600), keyed by server URL.
package credentials

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// File is the credentials file.
type File struct {
	// Default is the server of the most recent login, used when no server is given.
	Default string            `json:"default,omitempty"`
	Servers map[string]*Login `json:"servers"`
}

// Login is a session on one server.
type Login struct {
	Token   string `json:"token"`
	Account string `json:"account,omitempty"`
}

// Path is where the credentials file lives; getenv reads XDG_CONFIG_HOME.
func Path(getenv func(string) string) (string, error) {
	dir := getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "forge-pages", "credentials.json"), nil
}

// Load reads the credentials file at path. A missing file is an empty one.
func Load(path string) (*File, error) {
	f := &File{Servers: map[string]*Login{}}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	if err := json.Unmarshal(raw, f); err != nil {
		return &File{Servers: map[string]*Login{}}, fmt.Errorf("%s: %w", path, err)
	}
	if f.Servers == nil {
		f.Servers = map[string]*Login{}
	}
	return f, nil
}

// Token is the session token for server, or "".
func (f *File) Token(server string) string {
	if l := f.Servers[server]; l != nil {
		return l.Token
	}
	return ""
}

// Save writes the file atomically with mode 0600.
func (f *File) Save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
