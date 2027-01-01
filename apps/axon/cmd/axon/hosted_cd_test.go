package main

import (
	"testing"

	"github.com/cheetahbyte/axon/internal/config"
)

func TestHostedCDIsAvailableOnlyInAnOptedInLocalSession(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		local, setting, enabled bool
	}{
		{"opted-in local session", true, true, true},
		{"default local session", true, false, false},
		{"remote attachment with local setting", false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := attachUI{localHost: tc.local, localSettings: config.Settings{ChangeDirectory: tc.setting}}
			if got := a.hostedCDEnabled(); got != tc.enabled {
				t.Errorf("hostedCDEnabled() = %v, want %v", got, tc.enabled)
			}
		})
	}
}
