package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSetEnabledModelsKeepsOtherSettings(t *testing.T) {
	root, elsewhere := t.TempDir(), filepath.Join(t.TempDir(), "shared.json")
	if err := os.WriteFile(elsewhere, []byte(`{"theme":"dark","enabledModels":["old/m"],"unknown":{"big":12345678901234567890}}`), 0o640); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "settings.json")
	if err := os.Symlink(elsewhere, link); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		refs []string
		want string
	}{
		{[]string{"b/2", "a/1"}, "{\n  \"theme\": \"dark\",\n  \"enabledModels\": [\n    \"b/2\",\n    \"a/1\"\n  ],\n  \"unknown\": {\n    \"big\": 12345678901234567890\n  }\n}\n"},
		{nil, "{\n  \"theme\": \"dark\",\n  \"unknown\": {\n    \"big\": 12345678901234567890\n  }\n}\n"},
	} {
		if err := SetEnabledModels(root, step.refs); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(elsewhere)
		if err != nil || string(data) != step.want {
			t.Fatalf("settings = %s, err %v; want %s", data, err, step.want)
		}
		if got, err := EnabledModels(root); err != nil || !slices.Equal(got, step.refs) {
			t.Fatalf("enabled models = %v, err %v; want %v", got, err, step.refs)
		}
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the symlink was replaced: %v, %v", info, err)
	}
	if info, err := os.Stat(elsewhere); err != nil || info.Mode().Perm() != 0o640 {
		t.Errorf("permissions changed: %v, %v", info, err)
	}
}

func TestSetEnabledModelsCreatesSettings(t *testing.T) {
	root := filepath.Join(t.TempDir(), "new")
	if err := SetEnabledModels(root, []string{"a/1"}); err != nil {
		t.Fatal(err)
	}
	if got, err := EnabledModels(root); err != nil || !slices.Equal(got, []string{"a/1"}) {
		t.Fatalf("enabled models = %v, err %v", got, err)
	}
}

func TestSetEnabledModelsLeavesInvalidSettingsAlone(t *testing.T) {
	for _, data := range []string{`{"theme":`, `[1]`} {
		root := t.TempDir()
		path := filepath.Join(root, "settings.json")
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := SetEnabledModels(root, []string{"a/1"}); err == nil {
			t.Errorf("rewrote invalid settings %q", data)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != data {
			t.Errorf("settings = %q, err %v; want %q", got, err, data)
		}
	}
}
