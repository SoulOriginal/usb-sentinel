// SPDX-License-Identifier: GPL-2.0-or-later

// Package history persists the device-mode history owned by internal/core.
package history

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"usbsentinel/internal/core"
)

const (
	version  = 1
	fileMode = 0o600
	dirMode  = 0o700
)

// ErrCorrupt reports an unreadable or unknown-version history file. Load
// returns it together with an empty history after copying the file to
// "<path>.bad".
var ErrCorrupt = errors.New("history: corrupt file")

// Store reads and writes the history file.
type Store struct {
	path    string
	fs      FS
	marshal func(any) ([]byte, error)
}

// NewStore returns a store for path; a nil fs means the real file system.
func NewStore(path string, fsys FS) *Store {
	if fsys == nil {
		fsys = osFS{}
	}

	return &Store{path: path, fs: fsys, marshal: json.Marshal}
}

// DefaultPath returns $STATE_DIRECTORY/devices.json when systemd set
// STATE_DIRECTORY (the unit's StateDirectory=, the one writable place under
// its sandbox; of several, the first), else
// $XDG_STATE_HOME/usb-sentinel/devices.json, else
// $HOME/.local/state/usb-sentinel/devices.json, or "" when none is usable.
// Relative paths are ignored.
func DefaultPath(getenv func(string) string) string {
	if dir, _, _ := strings.Cut(getenv("STATE_DIRECTORY"), ":"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "devices.json")
	}

	base := getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(base) {
		home := getenv("HOME")
		if !filepath.IsAbs(home) {
			return ""
		}

		base = filepath.Join(home, ".local", "state")
	}

	return filepath.Join(base, "usb-sentinel", "devices.json")
}

type file struct {
	Version int `json:"version"`
	core.History
}

// Load returns the stored history. A missing file yields an empty history and
// a nil error; a corrupt one yields an empty history and ErrCorrupt.
func (s *Store) Load() (core.History, error) {
	data, err := s.fs.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return core.History{}, nil
	}

	if err != nil {
		return core.History{}, fmt.Errorf("history: read: %w", err)
	}

	var f file
	if jerr := json.Unmarshal(data, &f); jerr != nil || f.Version != version {
		cerr := fmt.Errorf("%w: %s", ErrCorrupt, reason(jerr, f.Version))
		if werr := s.fs.WriteFile(s.path+".bad", data, fileMode); werr != nil {
			cerr = errors.Join(cerr, fmt.Errorf("history: keep .bad copy: %w", werr))
		}

		return core.History{}, cerr
	}

	return f.History, nil
}

func reason(err error, v int) string {
	if err != nil {
		return strings.TrimSpace(err.Error())
	}

	return fmt.Sprintf("unsupported version %d", v)
}

// Save writes h atomically (temp file + rename) with mode 0600 in a 0700 dir.
func (s *Store) Save(h core.History) error {
	data, err := s.marshal(file{Version: version, History: h})
	if err != nil {
		return fmt.Errorf("history: encode: %w", err)
	}

	if err := s.fs.MkdirAll(filepath.Dir(s.path), dirMode); err != nil {
		return fmt.Errorf("history: mkdir: %w", err)
	}

	// The temp name is fixed: exactly one saver (the runner) exists.
	tmp := s.path + ".tmp"
	if err := s.fs.WriteFile(tmp, data, fileMode); err != nil {
		return fmt.Errorf("history: write: %w", err)
	}

	if err := s.fs.Rename(tmp, s.path); err != nil {
		if r, ok := s.fs.(remover); ok {
			_ = r.Remove(tmp)
		}

		return fmt.Errorf("history: rename: %w", err)
	}

	return nil
}
