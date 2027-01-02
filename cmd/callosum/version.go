package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/update"
)

const versionCheckTimeout = 5 * time.Second

func versionCommand(args []string, out, errOut io.Writer) int {
	var cli struct {
		Check bool `help:"Check GitHub for a newer release now."`
		JSON  bool `name:"json" help:"Print version and update status as JSON."`
	}
	parsed, code := parseCLI("callosum version", &cli, args, out, errOut)
	if parsed == nil {
		return code
	}

	dir := dataDir()
	checker := update.New(update.Options{DataDir: dir})
	defer checker.Close()

	ctx, cancel := context.WithTimeout(context.Background(), versionCheckTimeout)
	defer cancel()

	st := checkVersionStatus(ctx, checker, dir, cli.Check)
	if cli.JSON {
		if err := json.NewEncoder(out).Encode(st); err != nil {
			_, _ = fmt.Fprintln(errOut, "callosum:", err)
			return 1
		}
		return 0
	}
	writeVersionStatus(out, st)
	return 0
}

func checkVersionStatus(ctx context.Context, checker *update.Checker, dir string, force bool) update.Status {
	var st update.Status
	if force {
		st, _ = checker.Refresh(ctx)
	} else {
		st = checker.Cached()
	}
	if dir == "" {
		return st
	}
	for _, h := range client.LocalHosts(ctx, dir) {
		if h.UpdatePending {
			st.UpdatePending = true
		}
		if !st.UpdateAvailable && h.UpdateAvailable {
			st.UpdateAvailable = true
			st.LatestVersion = h.LatestVersion
			st.ReleaseURL = h.ReleaseURL
		}
	}
	return st
}

func writeVersionStatus(out io.Writer, st update.Status) {
	if st.Revision != "" {
		rev := st.Revision[:min(7, len(st.Revision))]
		_, _ = fmt.Fprintf(out, "callosum %s (%s)\n", st.Version, rev)
	} else {
		_, _ = fmt.Fprintf(out, "callosum %s\n", st.Version)
	}
	if st.UpdatePending {
		_, _ = fmt.Fprintln(out, "A newer Callosum binary is installed on disk; the running host will restart when idle.")
		return
	}
	if !st.UpdateAvailable || st.LatestVersion == "" {
		return
	}
	if st.ReleaseURL != "" {
		_, _ = fmt.Fprintf(out, "Update available: v%s (%s) — run: brew upgrade callosum\n", st.LatestVersion, st.ReleaseURL)
		return
	}
	_, _ = fmt.Fprintf(out, "Update available: v%s — run: brew upgrade callosum\n", st.LatestVersion)
}
