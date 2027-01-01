package main

import (
	"runtime/debug"
	"strings"
)

const pseudoHash = 12

func buildCommit() (commit string, modified bool) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "", false
	}
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			commit = s.Value
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	if commit != "" {
		return commit, modified
	}
	return versionCommit(info.Main.Version), false
}

func versionCommit(version string) string {
	version, _, _ = strings.Cut(version, "+")
	i := strings.LastIndexByte(version, '-')
	if i < 0 || len(version)-i-1 != pseudoHash {
		return ""
	}
	return version[i+1:]
}

func short(commit string) string {
	switch {
	case commit == "":
		return "dev"
	case strings.HasPrefix(commit, "v"):
		return commit
	}
	return commit[:min(shortSHA, len(commit))]
}
