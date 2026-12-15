// Package binding reads and writes the per-directory .pigeon/ state.
package binding

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

// StateDir is the name of pigeon's state directory, both locally (inside the
// sync root) and remotely (inside the bound remote directory).
const StateDir = ".pigeon"

// Config is the content of .pigeon/config.toml.
type Config struct {
	SSH   string `toml:"ssh"`   // ssh host alias
	Dir   string `toml:"dir"`   // absolute remote directory
	Rsync bool   `toml:"rsync"` // transfer with rsync (detected at bind time)
}

// Binding is a sync root and its configuration.
type Binding struct {
	Root string // absolute local directory that holds .pigeon/config.toml
	Config
}

// ErrNotBound is returned by Find when no binding exists above start.
var ErrNotBound = errors.New("not bound")

// Find walks up from start to the nearest directory with .pigeon/config.toml.
func Find(start string) (*Binding, error) {
	dir := start
	for {
		p := filepath.Join(dir, StateDir, "config.toml")
		data, err := os.ReadFile(p)
		if err == nil {
			var c Config
			if err := toml.Unmarshal(data, &c); err != nil {
				return nil, fmt.Errorf("read %s: %w", p, err)
			}
			if c.SSH == "" || c.Dir == "" {
				return nil, fmt.Errorf("%s: ssh and dir must be set", p)
			}
			return &Binding{Root: dir, Config: c}, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil, ErrNotBound
		}
		dir = parent
	}
}

// Write creates root/.pigeon/ with a self-ignoring .gitignore and config.toml,
// and drops any manifest cache left from an earlier binding.
func Write(root string, c Config) error {
	sd := filepath.Join(root, StateDir)
	if err := os.MkdirAll(sd, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(sd, ".gitignore"), []byte("*\n"), 0o644); err != nil {
		return err
	}
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(c); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(sd, "config.toml"), buf.Bytes(), 0o644); err != nil {
		return err
	}
	if err := os.Remove(ManifestCache(root)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Remove deletes root/.pigeon/.
func Remove(root string) error {
	return os.RemoveAll(filepath.Join(root, StateDir))
}

// ManifestCache is the local copy of the last pushed manifest.
func ManifestCache(root string) string {
	return filepath.Join(root, StateDir, "manifest")
}
