package app

import (
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/config"
	somaconfig "github.com/cheetahbyte/soma/pkg/config"
)

func TestNewProviderRejectsNonSoma(t *testing.T) {
	cfg := &config.Config{Config: &somaconfig.Config{Root: t.TempDir()}}
	_, err := newProvider(cfg, config.ProviderConfig{Name: "openai", API: "openai-responses"})
	if err == nil {
		t.Fatal("expected error for non-soma provider, got nil")
	}
	if !strings.Contains(err.Error(), `only supports "soma" providers`) {
		t.Fatalf("unexpected error: %v", err)
	}
}
