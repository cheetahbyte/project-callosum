//go:build darwin || linux

package background

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

// systemd runs units of the user's own service manager. That one starts at
// login, or at boot when an administrator enables lingering for the user.
type systemd struct {
	ctl  tool
	home string
}

func newSystemd(home string, uid int) *systemd {
	return &systemd{home: home, ctl: tool{path: "/usr/bin/systemctl", env: []string{
		"PATH=/usr/bin:/bin", "LC_ALL=C", "HOME=" + home, "XDG_RUNTIME_DIR=/run/user/" + strconv.Itoa(uid),
	}}}
}

func (s *systemd) path(label string) string {
	return filepath.Join(s.home, ".config", "systemd", "user", label+".service")
}

func (s *systemd) logs(label string) string { return "journalctl --user -u " + label }

// userUnitTemplate starts at most twice a minute, see restartsOnError. The ':' of ExecStart
// keeps systemd from substituting variables in arguments.
const userUnitTemplate = `# {mark}
[Unit]
Description=Callosum {role}
StartLimitIntervalSec=0

[Service]
Type=exec
WorkingDirectory={directory}
{env}ExecStart={command}
Restart={restart}
RestartSec=30
TimeoutStopSec=30
KillMode=mixed
OOMPolicy=continue

[Install]
WantedBy=default.target
`

func (s *systemd) render(_ string, job Job) []byte {
	command := []string{quoteUnit(":" + job.Executable)}
	for _, arg := range job.Args {
		command = append(command, quoteUnit(arg))
	}
	var env strings.Builder
	for _, v := range environment(job) {
		env.WriteString("Environment=" + quoteUnit(v.name+"="+v.value) + "\n")
	}
	restart := "on-abnormal"
	if restartsOnError(job) {
		restart = "on-failure"
	}
	return []byte(strings.NewReplacer(
		"{mark}", mark+string(noDigest), "{role}", job.Role, "{restart}", restart, "{env}", env.String(), "{command}", strings.Join(command, " "),
		"{directory}", strings.ReplaceAll(job.Directory, "%", "%%"),
	).Replace(userUnitTemplate))
}

// quoteUnit quotes a word of a unit file; it has no control characters.
func quoteUnit(word string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%").Replace(word) + `"`
}

func (s *systemd) query(ctx context.Context, label string) (loaded, error) {
	out, err := s.ctl.run(ctx, "--user", "show", "--property=FragmentPath,MainPID", label+".service")
	if err != nil {
		return loaded{}, fmt.Errorf("%w (it needs systemd with a login session of this user)", err)
	}
	var now loaded
	for line := range strings.Lines(out) {
		switch key, value, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "="); key {
		case "FragmentPath":
			now.source = value
		case "MainPID":
			now.running = value != "0"
		}
	}
	return now, nil
}

func (s *systemd) start(ctx context.Context, label string, _ loaded) error {
	if _, err := s.ctl.run(ctx, "--user", "daemon-reload"); err != nil {
		return err
	}
	for _, verb := range []string{"enable", "start"} {
		if _, err := s.ctl.run(ctx, "--user", verb, label+".service"); err != nil {
			return err
		}
	}
	return nil
}

func (s *systemd) stop(ctx context.Context, label string) error {
	_, err := s.ctl.run(ctx, "--user", "stop", label+".service")
	return err
}

func (s *systemd) disable(ctx context.Context, label string) error {
	_, err := s.ctl.run(ctx, "--user", "disable", label+".service")
	return err
}

func (s *systemd) removed(ctx context.Context) error {
	_, err := s.ctl.run(ctx, "--user", "daemon-reload")
	return err
}
