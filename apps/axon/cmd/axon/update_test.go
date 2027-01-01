package main

import (
	"runtime/debug"
	"testing"
	"time"
)

func TestUpdateNoticeRequiresNewerBuild(t *testing.T) {
	const current = "v0.0.0-20261212103000-123456789abc"
	const other = "v0.0.0-20261212103100-fedcba987654"
	info := &debug.BuildInfo{}
	info.Main.Version = current
	now := time.Date(2026, 12, 12, 10, 30, 0, 0, time.UTC)
	if got := buildTime(info); !got.Equal(now) {
		t.Fatalf("installed build time = %v", got)
	}
	info.Settings = []debug.BuildSetting{{Key: "vcs.time", Value: "2026-12-12T10:29:00Z"}}
	if got := buildTime(info); !got.Equal(now.Add(-time.Minute)) {
		t.Fatalf("checkout build time = %v", got)
	}
	for _, tc := range []struct {
		version string
		delta   time.Duration
		want    bool
	}{
		{current, time.Minute, false}, {other, -time.Minute, false}, {other, 0, false}, {other, time.Minute, true}, {"", time.Minute, false},
	} {
		if got := newerBuild("123456789abcdef", now, tc.version, now.Add(tc.delta)); got != tc.want {
			t.Errorf("update %q (%v) = %t", tc.version, tc.delta, got)
		}
	}
}
