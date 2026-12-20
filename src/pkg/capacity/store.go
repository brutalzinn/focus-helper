package capacity

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Store persists ModeState to a small JSON file, atomically rewritten on
// every save so a crash never leaves a half-written file behind.
type Store struct {
	path string
}

// NewStore builds a Store backed by path. The parent directory must exist.
func NewStore(path string) *Store {
	return &Store{path: path}
}

// Load reads the persisted mode, or ModeNormal if the file is missing or
// unreadable/corrupt.
func (s *Store) Load() ModeState {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return ModeState{Mode: ModeNormal}
	}
	var state ModeState
	if err := json.Unmarshal(data, &state); err != nil || !state.Mode.valid() {
		return ModeState{Mode: ModeNormal}
	}
	return state
}

// Save atomically rewrites the persisted mode.
func (s *Store) Save(state ModeState) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	tmp, err := os.CreateTemp(dir, ".runtime-state-*.json.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}
	return os.Rename(tmpPath, s.path)
}
