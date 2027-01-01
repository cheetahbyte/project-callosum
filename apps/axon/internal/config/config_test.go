package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLoadSettingsAcceptsFieldsTheTerminalDoesNotRead(t *testing.T) {
	root := t.TempDir()
	t.Setenv("AXON_HOME", root)
	data := `{"defaultModel":"demo/main","bash":{"prefix":"x","env":{"A":"b"}},"check":{"timeout":5},"paths":{"skills":["/s"]},"codemode":false,
		"theme":"dark","accent":"#112233","header":false,"statusLine":["context"],"unknown":[1]}`
	if err := os.WriteFile(filepath.Join(root, "settings.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	gotRoot, settings, err := LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if gotRoot != root || settings.Theme != "dark" || settings.Accent != "#112233" || settings.Header == nil || *settings.Header || !slices.Equal(settings.StatusLine, []string{"context"}) {
		t.Fatalf("root %q, settings %+v", gotRoot, settings)
	}
}

func TestLoadSettingsWithoutFile(t *testing.T) {
	root := t.TempDir()
	t.Setenv("AXON_HOME", root)
	gotRoot, settings, err := LoadSettings()
	if err != nil || gotRoot != root || settings.Theme != "" || settings.Header != nil {
		t.Fatalf("root %q, settings %+v, err %v", gotRoot, settings, err)
	}
}
