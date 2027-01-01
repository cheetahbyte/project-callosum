package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// SetEnabledModels writes refs as enabledModels in settings.json, or removes
// the key when refs is empty. The other keys keep their order and values; the
// file is rewritten with two-space indentation, through a symlink and with its
// permissions kept.
func SetEnabledModels(root string, refs []string) error { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	path := filepath.Join(root, "settings.json")
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	mode := fs.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	data, err := os.ReadFile(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	keys, values, err := topLevel(data)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	value, err := json.Marshal(refs)
	if err != nil {
		return err
	}
	at := -1
	for i, k := range keys {
		if k == "enabledModels" {
			at = i
		}
	}
	switch {
	case len(refs) == 0 && at >= 0:
		keys = append(keys[:at], keys[at+1:]...)
		values = append(values[:at], values[at+1:]...)
	case len(refs) == 0:
	case at >= 0:
		values[at] = value
	default:
		keys, values = append(keys, "enabledModels"), append(values, value)
	}
	var b bytes.Buffer
	b.WriteString("{")
	for i, k := range keys {
		if i > 0 {
			b.WriteString(",")
		}
		name, _ := json.Marshal(k)
		b.WriteString("\n  ")
		b.Write(name)
		b.WriteString(": ")
		if err := json.Indent(&b, values[i], "  ", "  "); err != nil {
			return err
		}
	}
	if len(keys) > 0 {
		b.WriteString("\n")
	}
	b.WriteString("}\n")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".settings-*.json")
	if err != nil {
		return err
	}
	_, err = f.Write(b.Bytes())
	if err == nil {
		err = f.Chmod(mode)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// topLevel splits a JSON object into its keys and raw values, in order.
func topLevel(data []byte) ([]string, []json.RawMessage, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, nil, errors.New("not a JSON object")
	}
	var keys []string
	var values []json.RawMessage
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, nil, err
		}
		k, _ := t.(string)
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, nil, err
		}
		keys, values = append(keys, k), append(values, v)
	}
	return keys, values, nil
}
