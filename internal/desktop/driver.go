package desktop

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	maxDescription = 32 << 10
	maxTyped       = 16 << 10
	driverTimeout  = time.Minute
)

// ErrUnknownOutcome marks an action that was sent but not confirmed. It may
// have happened, so it must not be repeated without looking first. Any other
// error from a Driver means that nothing was done.
var ErrUnknownOutcome = errors.New("the desktop action may have happened; inspect before trying again")

var (
	bundleID   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*(\.[A-Za-z0-9-]+){2,}$`)
	reasonCode = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	elementID  = regexp.MustCompile(`^(s[0-9a-f]{8}):[0-9]+$`)
)

type windowTarget struct{ pid, window int }

// cuaDriver runs the installed Cua Driver CLI, which reaches the desktop
// through its own service and permissions.
type cuaDriver struct {
	path string

	mu        sync.Mutex
	session   string
	snapshots map[string]windowTarget // Latest snapshot of each window read.
}

// NewDriver uses the Cua Driver executable at the absolute path.
func NewDriver(path string) (Driver, error) {
	info, err := os.Stat(path)
	if !filepath.IsAbs(path) || err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("the Cua Driver executable was not found")
	}
	return &cuaDriver{path: path}, nil
}

func (d *cuaDriver) Act(ctx context.Context, r Request) (Response, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Response{}, err
	}
	if d.session == "" {
		d.session = "callosum-" + strings.ToLower(rand.Text()[:12])
		d.snapshots = map[string]windowTarget{}
	}
	switch r.Action {
	case "apps":
		return d.apps(ctx, r.App)
	case "launch":
		return d.launch(ctx, r.App)
	case "windows":
		return d.windows(ctx, r)
	case "inspect":
		return d.inspect(ctx, windowTarget{r.PID, r.Window})
	case "screenshot":
		return d.screenshot(ctx, windowTarget{r.PID, r.Window})
	case "click", "type":
		return d.input(ctx, r)
	}
	return Response{}, errors.New("unsupported desktop action")
}

// Release ends the automation session. Applications stay open.
func (d *cuaDriver) Release(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.session == "" {
		return nil
	}
	err := d.call(ctx, "end_session", map[string]any{}, nil)
	d.session, d.snapshots = "", nil
	return err
}

func (d *cuaDriver) apps(ctx context.Context, filter string) (Response, error) {
	var out struct {
		Apps []struct {
			Name     string `json:"name"`
			BundleID string `json:"bundle_id"`
			Path     string `json:"launch_path"`
			PID      int    `json:"pid"`
			Running  bool   `json:"running"`
		} `json:"apps"`
	}
	if err := d.call(ctx, "list_apps", map[string]any{}, &out); err != nil {
		return Response{}, err
	}
	if out.Apps == nil {
		return Response{}, errUnusable
	}
	var b strings.Builder
	filter = strings.ToLower(filter)
	// Running apps first: they survive truncation of a long list.
	for _, running := range []bool{true, false} {
		for _, a := range out.Apps {
			if a.Running != running || !strings.Contains(strings.ToLower(a.Name+"\n"+a.BundleID+"\n"+a.Path), filter) {
				continue
			}
			fmt.Fprintf(&b, "%q", a.Name)
			if a.BundleID != "" {
				fmt.Fprintf(&b, " bundle=%q", a.BundleID)
			}
			if a.Path != "" {
				fmt.Fprintf(&b, " path=%q", a.Path)
			}
			if a.Running {
				fmt.Fprintf(&b, " running pid=%d", a.PID)
			}
			b.WriteByte('\n')
		}
	}
	if b.Len() == 0 {
		return Response{Text: "No matching applications."}, nil
	}
	return Response{Text: bounded(b.String())}, nil
}

type windowInfo struct {
	ID       int    `json:"window_id"`
	PID      int    `json:"pid"`
	App      string `json:"app_name"`
	Title    string `json:"title"`
	Kind     string `json:"kind"`
	Z        *int   `json:"z_index"`
	OnScreen bool   `json:"is_on_screen"`
}

func (d *cuaDriver) launch(ctx context.Context, app string) (Response, error) {
	args := map[string]any{}
	switch {
	case app == "" || !utf8.ValidString(app):
		return Response{}, errors.New("name the application to launch")
	case !filepath.IsAbs(app) && strings.ContainsRune(app, '/'):
		return Response{}, errors.New("the application path must be absolute")
	case bundleID.MatchString(app) && !strings.HasSuffix(app, ".app"):
		args["bundle_id"] = app
	default:
		args["name"] = app
	}
	var out struct {
		PID     int          `json:"pid"`
		Windows []windowInfo `json:"windows"`
	}
	if err := d.call(ctx, "launch_app", args, &out); err != nil {
		return Response{}, err
	}
	if out.PID <= 0 {
		return Response{}, ErrUnknownOutcome
	}
	return Response{Text: fmt.Sprintf("launch: pid=%d\n%s", out.PID, describeWindows(out.Windows))}, nil
}

func (d *cuaDriver) windows(ctx context.Context, r Request) (Response, error) {
	args := map[string]any{}
	if r.PID != 0 {
		args["pid"] = r.PID
	}
	if r.App != "" {
		args["app"] = r.App
	}
	var out struct {
		Windows []windowInfo `json:"windows"`
	}
	if err := d.call(ctx, "list_windows", args, &out); err != nil {
		return Response{}, err
	}
	if out.Windows == nil {
		return Response{}, errUnusable
	}
	return Response{Text: describeWindows(out.Windows)}, nil
}

func describeWindows(windows []windowInfo) string {
	windows = slices.DeleteFunc(windows, func(w windowInfo) bool { return w.Kind == "window_sharing_indicator" })
	if len(windows) == 0 {
		return "No windows. An application that just started may need a moment; list its windows again."
	}
	depth := func(w windowInfo) int {
		if w.Z == nil {
			return -1
		}
		return *w.Z
	}
	slices.SortStableFunc(windows, func(a, b windowInfo) int { return cmp.Compare(depth(b), depth(a)) })
	var b strings.Builder
	b.WriteString("Windows, frontmost first:\n")
	for _, w := range windows {
		fmt.Fprintf(&b, "window=%d pid=%d app=%q title=%q", w.ID, w.PID, w.App, w.Title)
		if !w.OnScreen {
			b.WriteString(" off-screen")
		}
		b.WriteByte('\n')
	}
	return bounded(b.String())
}

type windowState struct {
	PID        int    `json:"pid"`
	Window     int    `json:"window_id"`
	Snapshot   string `json:"snapshot_id"`
	Tree       string `json:"tree_markdown"`
	Truncated  bool   `json:"truncated"`
	Degraded   string `json:"degraded_reason"`
	FrameValid *bool  `json:"screenshot_frame_valid"`
	MIME       string `json:"screenshot_mime_type"`
	PNG        []byte `json:"screenshot_png_b64"`
}

func (d *cuaDriver) read(ctx context.Context, t windowTarget, args map[string]any) (windowState, error) {
	var s windowState
	if t.pid <= 0 || t.window <= 0 {
		return s, errors.New("name the pid and window to use; the windows action lists them")
	}
	args["pid"], args["window_id"] = t.pid, t.window
	if err := d.call(ctx, "get_window_state", args, &s); err != nil {
		return s, err
	}
	if s.PID != 0 && s.PID != t.pid || s.Window != 0 && s.Window != t.window {
		return s, errors.New("the desktop driver answered for another window")
	}
	return s, nil
}

func (d *cuaDriver) inspect(ctx context.Context, t windowTarget) (Response, error) {
	d.forget(t)
	s, err := d.read(ctx, t, map[string]any{"include_screenshot": false, "tree_format": "markdown", "max_elements": 500})
	if err != nil {
		return Response{}, err
	}
	reason := ""
	if s.Degraded != "" {
		reason = code(s.Degraded, "degraded")
	}
	if s.Tree == "" {
		return Response{}, fmt.Errorf("the window has no readable elements (%s); a screenshot may still work", cmp.Or(reason, "empty"))
	}
	if !elementID.MatchString(s.Snapshot + ":0") {
		return Response{}, errUnusable
	}
	d.snapshots[s.Snapshot] = t
	var b strings.Builder
	fmt.Fprintf(&b, "window=%d pid=%d; the element for row [N] is %q\n", t.window, t.pid, s.Snapshot+":N")
	if reason != "" {
		fmt.Fprintf(&b, "The tree may be incomplete: %s\n", reason)
	}
	if s.Truncated {
		b.WriteString("The driver truncated the tree.\n")
	}
	b.WriteString(s.Tree)
	return Response{Text: bounded(b.String())}, nil
}

func (d *cuaDriver) forget(t windowTarget) {
	for id, target := range d.snapshots {
		if target == t {
			delete(d.snapshots, id)
		}
	}
}

func (d *cuaDriver) screenshot(ctx context.Context, t windowTarget) (Response, error) {
	for _, edge := range []int{1568, 1024, 640, 320} {
		// Looking keeps the elements of the last inspection valid.
		s, err := d.read(ctx, t, map[string]any{"include_accessibility_tree": false, "display_only": true, "max_image_dimension": edge})
		if err != nil {
			return Response{}, err
		}
		if s.FrameValid != nil && !*s.FrameValid || s.MIME != "image/png" {
			return Response{}, errors.New("the driver could not capture this window")
		}
		if _, err = png.DecodeConfig(bytes.NewReader(s.PNG)); err != nil {
			return Response{}, errors.New("the driver returned no valid PNG")
		}
		if len(s.PNG) <= MaxScreenshot {
			return Response{Text: fmt.Sprintf("Screenshot of window=%d pid=%d", t.window, t.pid), PNG: s.PNG}, nil
		}
	}
	return Response{}, errors.New("the screenshot exceeds the size limit")
}

func (d *cuaDriver) input(ctx context.Context, r Request) (Response, error) {
	m := elementID.FindStringSubmatch(r.Element)
	if m == nil {
		return Response{}, errors.New("name an element from the last inspection")
	}
	t, ok := d.snapshots[m[1]]
	if !ok {
		return Response{}, errors.New("the element is out of date; inspect the window again")
	}
	if r.PID != 0 && r.PID != t.pid || r.Window != 0 && r.Window != t.window {
		return Response{}, errors.New("the element belongs to another window")
	}
	tool := "click"
	args := map[string]any{
		"target":        map[string]any{"kind": "window", "pid": t.pid, "window_id": t.window},
		"element_token": r.Element, "delivery_mode": "background",
	}
	if r.Action == "type" {
		if r.Text == "" || len(r.Text) > maxTyped || !utf8.ValidString(r.Text) {
			return Response{}, fmt.Errorf("the text must be 1 to %d bytes of valid UTF-8", maxTyped)
		}
		tool, args["text"], args["literal"] = "type_text", r.Text, true
	}
	var out struct {
		Effect string `json:"effect"`
	}
	err := d.call(ctx, tool, args, &out)
	if err == nil || errors.Is(err, ErrUnknownOutcome) {
		d.forget(t) // The window may have changed.
	}
	if err != nil {
		return Response{}, err
	}
	var text string
	switch out.Effect {
	case "confirmed":
		text = r.Action + ": confirmed"
	case "unverifiable":
		text = r.Action + ": sent, but its effect could not be verified. Check the window before repeating it."
	case "suspected_noop":
		text = r.Action + ": sent, but it seems to have had no effect."
	default:
		return Response{}, ErrUnknownOutcome
	}
	// The action is done; a failed look must not turn it into a failure.
	after, lookErr := d.inspect(ctx, t)
	if lookErr != nil {
		after.Text = "The window could not be read afterwards; list the windows and inspect again."
	}
	return Response{Text: bounded(text + "\n" + after.Text)}, nil
}

var errUnusable = errors.New("the desktop driver gave no usable answer")

// call runs one tool once. Arguments go through stdin, so typed text never
// appears in the process list, and errors carry no driver prose.
func (d *cuaDriver) call(ctx context.Context, tool string, args map[string]any, out any) error {
	args["session"] = d.session
	input, err := json.Marshal(args)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, driverTimeout)
	defer cancel()
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, d.path, "call", tool) //nolint:gosec // The operator's Cua Driver, with a fixed tool name.
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(input), &stdout, &stderr
	cmd.WaitDelay = time.Second
	runErr := cmd.Run()
	if cmd.Process == nil {
		return errors.New("the Cua Driver could not be started")
	}
	lost := errUnusable
	if tool == "launch_app" || tool == "click" || tool == "type_text" {
		lost = ErrUnknownOutcome
	}
	if ctx.Err() != nil {
		return errors.Join(lost, ctx.Err())
	}
	var status struct {
		Effect  string `json:"effect"`
		Status  string `json:"status"`
		Code    string `json:"code"`
		Refusal struct {
			Code string `json:"code"`
		} `json:"refusal"`
		Error json.RawMessage `json:"error"`
	}
	parseErr := json.Unmarshal(stdout.Bytes(), &status)
	if parseErr == nil && (status.Effect == "refused" || status.Status == "refused") {
		var detail struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(status.Error, &detail) // The error may be plain text.
		return fmt.Errorf("the desktop driver refused: %s", code(cmp.Or(status.Code, status.Refusal.Code, detail.Code), "refused"))
	}
	if runErr != nil {
		if strings.Contains(stderr.String(), "daemon is not running") {
			return errors.New("the Cua Driver is not running on this Computer")
		}
		if parseErr == nil && reasonCode.MatchString(status.Code) {
			return fmt.Errorf("%w (%s)", lost, status.Code)
		}
		return lost
	}
	if out == nil {
		return nil
	}
	if parseErr != nil || json.Unmarshal(stdout.Bytes(), out) != nil {
		return lost
	}
	return nil
}

// code keeps a machine-readable reason and drops anything else.
func code(s, fallback string) string {
	if reasonCode.MatchString(s) {
		return s
	}
	return fallback
}

func bounded(s string) string {
	const note = "\n(truncated)"
	s = strings.ToValidUTF8(s, "\uFFFD")
	if len(s) <= maxDescription {
		return s
	}
	end := maxDescription - len(note)
	for !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end] + note
}
