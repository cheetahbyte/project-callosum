package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

type setting struct {
	key   string
	value json.RawMessage
}

func EnabledModels(root string) ([]string, error) {
	var saved struct {
		EnabledModels []string `json:"enabledModels"`
	}
	err := readJSON(filepath.Join(root, "settings.json"), &saved)
	return saved.EnabledModels, err
}

func SetEnabledModels(root string, refs []string) error {
	path := filepath.Join(root, "settings.json")
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	mode := fs.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	var data json.RawMessage
	if err := readJSON(path, &data); err != nil {
		return err
	}
	settings, err := splitSettings(data)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	settings, err = withEnabledModels(settings, refs)
	if err != nil {
		return err
	}
	out, err := joinSettings(settings)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return replaceFile(path, out, mode)
}

func withEnabledModels(settings []setting, refs []string) ([]setting, error) {
	isScope := func(s setting) bool { return s.key == "enabledModels" }
	if len(refs) == 0 {
		return slices.DeleteFunc(settings, isScope), nil
	}
	value, err := json.Marshal(refs)
	if err != nil {
		return nil, err
	}
	at := slices.IndexFunc(settings, isScope)
	if at < 0 {
		return append(settings, setting{"enabledModels", value}), nil
	}
	settings[at].value = value
	return settings, nil
}

func splitSettings(data []byte) ([]setting, error) {
	if len(data) == 0 {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if start, err := dec.Token(); err != nil || start != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	var settings []setting
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := token.(string)
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		settings = append(settings, setting{key, value})
	}
	return settings, nil
}

func joinSettings(settings []setting) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("{")
	for i, s := range settings {
		if i > 0 {
			b.WriteString(",")
		}
		key, err := json.Marshal(s.key)
		if err != nil {
			return nil, err
		}
		b.WriteString("\n  ")
		b.Write(key)
		b.WriteString(": ")
		if err := json.Indent(&b, s.value, "  ", "  "); err != nil {
			return nil, err
		}
	}
	b.WriteString("\n}\n")
	return b.Bytes(), nil
}

func replaceFile(path string, data []byte, mode fs.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".settings-*.json")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(mode)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
