//go:build darwin || linux

package background

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Exit codes of launchctl.
const (
	launchdInProgress = 36  // bootout began and continues
	launchdNoDomain   = 112 // the user has no graphical session
	launchdNoService  = 113
)

// launchd runs LaunchAgents in the user's graphical session, which desktop
// control needs. A loaded service starts by itself, so a stopped one is
// unloaded.
type launchd struct {
	ctl      tool
	home     string
	domain   string
	stopWait time.Duration // longer than ExitTimeOut
}

func newLaunchd(home string, uid int) *launchd {
	return &launchd{
		ctl:  tool{path: "/bin/launchctl", env: []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LC_ALL=C"}},
		home: home, domain: "gui/" + strconv.Itoa(uid), stopWait: 45 * time.Second,
	}
}

func (l *launchd) path(label string) string {
	return filepath.Join(l.home, "Library", "LaunchAgents", label+".plist")
}

func (l *launchd) logs(label string) string {
	return filepath.Join(l.home, "Library", "Logs", "Callosum", label+".log")
}

// agentTemplate is a LaunchAgent. It starts at most twice a minute, see
// restartsOnError. ProcessType keeps builds of agents from being throttled.
const agentTemplate = `<?xml version="1.0" encoding="UTF-8"?>
<!-- {mark} -->
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>{label}</string>
	<key>ProgramArguments</key>
	<array>
{args}	</array>
{app}	<key>WorkingDirectory</key>
	<string>{directory}</string>
	<key>EnvironmentVariables</key>
	<dict>
{env}	</dict>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
{restart}	</dict>
	<key>ThrottleInterval</key>
	<integer>30</integer>
	<key>ExitTimeOut</key>
	<integer>30</integer>
	<key>ProcessType</key>
	<string>Interactive</string>
	<key>StandardOutPath</key>
	<string>{log}</string>
	<key>StandardErrorPath</key>
	<string>{log}</string>
</dict>
</plist>
`

func (l *launchd) render(label string, job Job) []byte {
	var args, env strings.Builder
	for _, arg := range append([]string{job.Executable}, job.Args...) {
		_, _ = fmt.Fprintf(&args, "\t\t<string>%s</string>\n", escapeXML(arg))
	}
	for _, v := range environment(job) {
		_, _ = fmt.Fprintf(&env, "\t\t<key>%s</key>\n\t\t<string>%s</string>\n", v.name, escapeXML(v.value))
	}
	restart := "\t\t<key>Crashed</key>\n\t\t<true/>\n"
	if restartsOnError(job) {
		restart = "\t\t<key>SuccessfulExit</key>\n\t\t<false/>\n"
	}
	app := ""
	if job.Role == RoleConnector && inDesktopApp(job.Executable) {
		app = "\t<key>AssociatedBundleIdentifiers</key>\n\t<array>\n\t\t<string>" + desktopBundleID + "</string>\n\t</array>\n"
	}
	return []byte(strings.NewReplacer(
		"{app}", app, "{mark}", mark+string(noDigest), "{label}", label, "{args}", args.String(), "{env}", env.String(), "{restart}", restart,
		"{directory}", escapeXML(job.Directory), "{log}", escapeXML(l.logs(label)),
	).Replace(agentTemplate))
}

// desktopBundleID is the CFBundleIdentifier of the Mac app.
const desktopBundleID = "com.cheetahbyte.callosum.desktop"

// inDesktopApp reports whether executable is a helper inside the Mac app. The
// connector then names the app, so that macOS shows its Local Network access
// and login item as the app's (TN3179). Any other program must not claim it.
func inDesktopApp(executable string) bool {
	macOS := filepath.Dir(executable)
	contents := filepath.Dir(macOS)
	if filepath.Base(macOS) != "MacOS" || filepath.Base(contents) != "Contents" || filepath.Ext(filepath.Dir(contents)) != ".app" {
		return false
	}
	info, err := os.ReadFile(filepath.Join(contents, "Info.plist")) //nolint:gosec // The bundle of the program being installed.
	if err != nil {
		return false
	}
	var plist plistNode
	return xml.Unmarshal(info, &plist) == nil && len(plist.Children) == 1 &&
		plist.Children[0].value("CFBundleIdentifier").Text == desktopBundleID
}

type plistNode struct {
	XMLName  xml.Name
	Text     string      `xml:",chardata"`
	Children []plistNode `xml:",any"`
}

// value returns what follows key in a dictionary.
func (n plistNode) value(key string) plistNode {
	for i, child := range n.Children {
		if child.XMLName.Local == "key" && child.Text == key && i+1 < len(n.Children) {
			return n.Children[i+1]
		}
	}
	return plistNode{}
}

func (l *launchd) parse(definition []byte) (Job, error) {
	var plist plistNode
	if err := xml.Unmarshal(definition, &plist); err != nil {
		return Job{}, err
	}
	if len(plist.Children) != 1 {
		return Job{}, errors.New("it is not a LaunchAgent")
	}
	agent := plist.Children[0]
	command := agent.value("ProgramArguments").Children
	if len(command) == 0 {
		return Job{}, errors.New("it has no command")
	}
	job := Job{Executable: command[0].Text, Directory: agent.value("WorkingDirectory").Text}
	for _, arg := range command[1:] {
		job.Args = append(job.Args, arg.Text)
	}
	var err error
	job.DriverDir, err = driverDir(agent.value("EnvironmentVariables").value("PATH").Text)
	return job, err
}

func escapeXML(text string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(text)) // a Builder does not fail
	return b.String()
}

// query reads the two fields it needs from launchctl print, whose format
// Apple does not promise. A service without a path is therefore an error,
// never taken for ours.
func (l *launchd) query(ctx context.Context, label string) (loaded, error) {
	out, err := l.ctl.run(ctx, "print", l.domain+"/"+label)
	if code := exitCode(err); code == launchdNoService || code == launchdNoDomain {
		return loaded{}, nil
	}
	if err != nil {
		return loaded{}, err
	}
	var now loaded
	for line := range strings.Lines(out) {
		// Fields of the service itself have one tab, nested ones more.
		line = strings.TrimSuffix(line, "\n")
		if source, ok := strings.CutPrefix(line, "\tpath = "); ok {
			now.source = source
		}
		if pid, ok := strings.CutPrefix(line, "\tpid = "); ok {
			now.running = pid != "0"
		}
	}
	if now.source == "" {
		return loaded{}, fmt.Errorf("launchctl does not say where %s comes from; it was left as it is", label)
	}
	return now, nil
}

func (l *launchd) start(ctx context.Context, label string, now loaded) error {
	if now.source != "" { // it is loaded, but has ended
		_, err := l.ctl.run(ctx, "kickstart", l.domain+"/"+label)
		return err
	}
	if err := os.MkdirAll(filepath.Dir(l.logs(label)), 0o700); err != nil {
		return err
	}
	// A service that was disabled in launchd cannot be loaded.
	_, err := l.ctl.run(ctx, "enable", l.domain+"/"+label)
	if err == nil {
		_, err = l.ctl.run(ctx, "bootstrap", l.domain, l.path(label))
	}
	if err != nil {
		return fmt.Errorf("%w (it needs you to be logged in on this Mac's screen)", err)
	}
	return nil
}

func (l *launchd) stop(ctx context.Context, label string) error {
	_, stopErr := l.ctl.run(ctx, "bootout", l.domain+"/"+label)
	wait := l.stopWait
	if stopErr != nil && exitCode(stopErr) != launchdInProgress {
		wait = 0 // look once: it may have been gone already
	}
	var err error
	gone := poll(ctx, wait, func() bool {
		var now loaded
		now, err = l.query(ctx, label)
		return err != nil || now.source == ""
	})
	switch {
	case err != nil:
		return errors.Join(stopErr, err)
	case gone:
		return nil
	case stopErr != nil:
		return stopErr
	}
	return errors.New("launchd has not stopped the service yet; check the status")
}

// disable has nothing to do: launchd forgets a service with its file.
func (l *launchd) disable(context.Context, string) error { return nil }

func (l *launchd) removed(context.Context) error { return nil }
