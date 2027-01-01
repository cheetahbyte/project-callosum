package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
)

// State holds session preferences and approved check commands.
type State struct {
	Thinking    map[string]string `json:"thinking"`    // by "provider/model"
	LastSession map[string]string `json:"lastSession"` // by working directory
	Checks      map[string]string `json:"checks"`      // approved check command by instruction file real path
}

// LoadState returns empty maps when state.json is missing or unreadable,
// since state only restores conveniences.
func LoadState(root string) State {
	var s State
	if data, err := os.ReadFile(filepath.Join(root, "state.json")); err == nil { // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
		_ = json.Unmarshal(data, &s)
	}
	if s.Thinking == nil {
		s.Thinking = map[string]string{}
	}
	if s.LastSession == nil {
		s.LastSession = map[string]string{}
	}
	if s.Checks == nil {
		s.Checks = map[string]string{}
	}
	return s
}

// UpdateState applies change to the current state under an exclusive lock,
// so concurrent axon processes do not overwrite each other's updates.
func UpdateState(root string, change func(*State)) error {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(root, "state.lock"), os.O_RDWR|os.O_CREATE, 0o600) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer func() { _ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN) }()

	s := LoadState(root)
	change(&s)
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(root, ".state-*.json")
	if err != nil {
		return err
	}
	_, err = f.Write(append(data, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), filepath.Join(root, "state.json"))
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}
