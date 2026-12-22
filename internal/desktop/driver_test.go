package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// TestMain also serves as the scripted Cua Driver CLI, so the driver runs a
// real process and no test reaches a desktop.
func TestMain(m *testing.M) {
	if strings.HasPrefix(filepath.Base(os.Args[0]), "cua-driver") {
		os.Exit(fakeCua(filepath.Dir(os.Args[0]), os.Args[1:]))
	}
	os.Exit(m.Run())
}

type fakeReply struct {
	Exit           int
	Stdout, Stderr string
	Hang           bool
}

type fakeCall struct {
	Tool string
	Argv []string
	Args map[string]any
}

const fakeWindows = `[
	{"window_id":7,"pid":100,"app_name":"Notes","title":"Main","z_index":1,"is_on_screen":true},
	{"window_id":8,"pid":100,"app_name":"Notes","title":"Confirm","z_index":3,"is_on_screen":true},
	{"window_id":9,"pid":200,"app_name":"Mail","title":"Inbox","z_index":2,"is_on_screen":true},
	{"window_id":10,"pid":200,"app_name":"Mail","title":"Hidden","z_index":null,"is_on_screen":false},
	{"window_id":11,"pid":200,"app_name":"Mail","title":"Sharing","z_index":9,"is_on_screen":true,"kind":"window_sharing_indicator"}]`

func fakeCua(dir string, argv []string) int {
	if len(argv) != 2 || argv[0] != "call" {
		return 64
	}
	call := fakeCall{Tool: argv[1], Argv: argv}
	if err := json.NewDecoder(os.Stdin).Decode(&call.Args); err != nil {
		return 65
	}
	line, _ := json.Marshal(call)
	log, err := os.OpenFile(filepath.Join(dir, "calls"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // Test fixture directory.
	if err != nil {
		return 66
	}
	_, _ = log.Write(append(line, '\n'))
	_ = log.Close()
	if data, err := os.ReadFile(filepath.Join(dir, call.Tool+".reply")); err == nil { //nolint:gosec // Test fixture directory.
		var r fakeReply
		_ = json.Unmarshal(data, &r)
		if r.Hang {
			time.Sleep(time.Minute)
		}
		fmt.Print(r.Stdout)
		fmt.Fprint(os.Stderr, r.Stderr)
		return r.Exit
	}
	out, _ := json.Marshal(fakeResult(dir, call))
	fmt.Print(string(out))
	return 0
}

func fakeResult(dir string, call fakeCall) any {
	switch call.Tool {
	case "list_apps":
		return map[string]any{"apps": []map[string]any{
			{"name": "Calculator", "bundle_id": "com.apple.calculator", "launch_path": "/System/Applications/Calculator.app", "pid": 0, "running": false},
			{"name": "Notes", "bundle_id": "com.apple.Notes", "pid": 100, "running": true}}}
	case "launch_app", "list_windows":
		var windows []map[string]any
		_ = json.Unmarshal([]byte(fakeWindows), &windows)
		var match []map[string]any
		for _, w := range windows {
			pid, byPID := call.Args["pid"]
			app, byApp := call.Args["app"]
			if call.Tool == "launch_app" {
				pid, byPID = float64(100), true
			}
			if (!byPID || w["pid"] == pid) && (!byApp || w["app_name"] == app) {
				match = append(match, w)
			}
		}
		return map[string]any{"pid": 100, "windows": match}
	case "get_window_state":
		state := map[string]any{"pid": call.Args["pid"], "window_id": call.Args["window_id"]}
		if call.Args["include_accessibility_tree"] == false {
			size := 1
			if _, err := os.Stat(filepath.Join(dir, "noisy")); err == nil { //nolint:gosec // Test fixture directory.
				edge, _ := call.Args["max_image_dimension"].(float64)
				size = int(edge)
			}
			state["screenshot_frame_valid"], state["screenshot_mime_type"], state["screenshot_png_b64"] = true, "image/png", noise(size)
			return state
		}
		calls, _ := os.ReadFile(filepath.Join(dir, "calls")) //nolint:gosec // Test fixture directory.
		state["snapshot_id"] = fmt.Sprintf("s%08x", bytes.Count(calls, []byte("\n")))
		state["tree_markdown"] = "- [0] AXButton \"Save\"\n- [1] AXTextField \"Name\" value=\"Ada\"\n"
		return state
	case "click", "type_text":
		return map[string]any{"effect": "confirmed", "route": "accessibility"}
	}
	return map[string]any{}
}

func noise(edge int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, edge, edge))
	_, _ = rand.NewChaCha8([32]byte{}).Read(img.Pix)
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

type driverFixture struct {
	t      *testing.T
	dir    string
	driver Driver
}

func newDriverFixture(t *testing.T) *driverFixture {
	t.Helper()
	// The race detector otherwise delays every exit of the scripted CLI by 1s.
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	f := &driverFixture{t: t, dir: t.TempDir()}
	self, err := os.Executable()
	check(t, err)
	exe := filepath.Join(f.dir, "cua-driver")
	check(t, os.Symlink(self, exe))
	f.driver, err = NewDriver(exe)
	check(t, err)
	return f
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (f *driverFixture) reply(tool string, r fakeReply) {
	f.t.Helper()
	data, err := json.Marshal(r)
	check(f.t, err)
	check(f.t, os.WriteFile(filepath.Join(f.dir, tool+".reply"), data, 0o600))
}

func (f *driverFixture) calls(tool string) []fakeCall {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.dir, "calls"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		f.t.Fatal(err)
	}
	var calls []fakeCall
	for line := range strings.Lines(string(data)) {
		var c fakeCall
		check(f.t, json.Unmarshal([]byte(line), &c))
		if c.Tool == tool {
			calls = append(calls, c)
		}
	}
	return calls
}

func (f *driverFixture) act(r Request) Response {
	f.t.Helper()
	res, err := f.driver.Act(f.t.Context(), r)
	check(f.t, err)
	return res
}

// refuse expects an error that promises nothing was done.
func (f *driverFixture) refuse(r Request) string {
	f.t.Helper()
	res, err := f.driver.Act(f.t.Context(), r)
	if err == nil || errors.Is(err, ErrUnknownOutcome) {
		f.t.Errorf("%s was not refused: %+v, %v", r.Action, res, err)
		return ""
	}
	return err.Error()
}

// inspect reads a window and returns the element prefix it announces.
func (f *driverFixture) inspect(pid, window int) string {
	f.t.Helper()
	return snapshotOf(f.t, f.act(Request{Action: "inspect", PID: pid, Window: window}).Text)
}

func snapshotOf(t *testing.T, text string) string {
	t.Helper()
	before, _, ok := strings.Cut(text, `:N"`)
	if !ok {
		t.Fatalf("no element handle in %q", text)
	}
	return before[strings.LastIndex(before, `"`)+1:]
}

func wantText(t *testing.T, got string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(got, p) {
			t.Errorf("%q does not contain %q", got, p)
		}
	}
}

func TestDriverFindsAppsAndWindows(t *testing.T) {
	f := newDriverFixture(t)
	apps := f.act(Request{Action: "apps"}).Text
	wantText(t, apps, "com.apple.calculator", "/System/Applications/Calculator.app", "running pid=100")
	if apps = f.act(Request{Action: "apps", App: "calc"}).Text; strings.Contains(apps, "Notes") {
		t.Errorf("filter ignored: %s", apps)
	}
	all := f.act(Request{Action: "windows"}).Text
	wantText(t, all, "Confirm", "Main", "window=9 pid=200", `"Hidden" off-screen`)
	if strings.Contains(all, "Sharing") || strings.Index(all, "Confirm") > strings.Index(all, "Inbox") {
		t.Errorf("windows are not the usable ones, frontmost first: %s", all)
	}
	for _, r := range []Request{{Action: "windows", PID: 200}, {Action: "windows", App: "Mail"}} {
		if text := f.act(r).Text; strings.Contains(text, "Notes") || !strings.Contains(text, "Inbox") {
			t.Errorf("wrong windows for %+v: %s", r, text)
		}
	}
}

func TestDriverLaunchesByNameBundleOrPath(t *testing.T) {
	f := newDriverFixture(t)
	for _, tc := range []struct{ app, key string }{
		{"Notes", "name"}, {"Draw.io", "name"}, {"com.apple.Notes", "bundle_id"},
		{"/tmp/builds/My App.app", "name"}, {"my.demo.app", "name"},
	} {
		wantText(t, f.act(Request{Action: "launch", App: tc.app}).Text, "pid=100", "window=7")
		calls := f.calls("launch_app")
		if got := calls[len(calls)-1].Args; got[tc.key] != tc.app {
			t.Errorf("launch %q sent %v", tc.app, got)
		}
	}
	before := len(f.calls("launch_app"))
	f.refuse(Request{Action: "launch"})
	f.refuse(Request{Action: "launch", App: "builds/Demo.app"})
	if len(f.calls("launch_app")) != before {
		t.Error("an unusable name was launched")
	}
}

func TestDriverOperatesTwoApplications(t *testing.T) {
	f := newDriverFixture(t)
	notes, mail := f.inspect(100, 7), f.inspect(200, 9)
	res := f.act(Request{Action: "click", Element: notes + ":0"})
	wantText(t, res.Text, "click: confirmed", "Save")
	fresh := snapshotOf(t, res.Text)
	wantText(t, f.act(Request{Action: "type", PID: 200, Window: 9, Element: mail + ":1", Text: "private words"}).Text, "type: confirmed")
	f.act(Request{Action: "click", Element: fresh + ":0"})

	typed, clicked := f.calls("type_text")[0], f.calls("click")[0]
	if typed.Args["text"] != "private words" || typed.Args["element_token"] != mail+":1" {
		t.Errorf("type arguments = %v", typed.Args)
	}
	if strings.Contains(strings.Join(typed.Argv, " "), "private") {
		t.Error("typed text is visible in the process list")
	}
	for _, tc := range []struct {
		call        fakeCall
		pid, window float64
	}{{clicked, 100, 7}, {typed, 200, 9}} {
		target, _ := tc.call.Args["target"].(map[string]any)
		if target["kind"] != "window" || target["pid"] != tc.pid || target["window_id"] != tc.window || tc.call.Args["delivery_mode"] != "background" {
			t.Errorf("%s target = %v", tc.call.Tool, tc.call.Args)
		}
	}
}

func TestDriverRefusesStaleOrMismatchedInput(t *testing.T) {
	f := newDriverFixture(t)
	old := f.inspect(100, 7)
	fresh := f.inspect(100, 7)
	for _, r := range []Request{
		{Action: "click"},
		{Action: "click", Element: "0"},
		{Action: "click", Element: "Save"},
		{Action: "click", Element: old + ":0"},
		{Action: "click", Element: "sffffffff:0"},
		{Action: "click", Element: fresh + ":0", PID: 200},
		{Action: "click", Element: fresh + ":0", Window: 8},
		{Action: "type", Element: fresh + ":1"},
		{Action: "type", Element: fresh + ":1", Text: "\xff"},
		{Action: "type", Element: fresh + ":1", Text: strings.Repeat("a", maxTyped+1)},
		{Action: "inspect"},
		{Action: "inspect", PID: 100},
		{Action: "screenshot", Window: 7},
		{Action: "drag"},
	} {
		f.refuse(r)
	}
	if n := len(f.calls("click")) + len(f.calls("type_text")); n != 0 {
		t.Fatalf("%d refused inputs were sent", n)
	}
	f.act(Request{Action: "click", Element: fresh + ":0"})
	f.refuse(Request{Action: "click", Element: fresh + ":0"})
}

func TestDriverRejectsAnAnswerForAnotherWindow(t *testing.T) {
	f := newDriverFixture(t)
	f.reply("get_window_state", fakeReply{Stdout: `{"pid":200,"window_id":9,"snapshot_id":"s00000001","tree_markdown":"[0] SECRET"}`})
	if msg := f.refuse(Request{Action: "inspect", PID: 100, Window: 7}); strings.Contains(msg, "SECRET") {
		t.Error("revealed another window")
	}
	f.refuse(Request{Action: "click", Element: "s00000001:0"})
}

func TestDriverScreenshotIsABoundedPNG(t *testing.T) {
	f := newDriverFixture(t)
	check(t, os.WriteFile(filepath.Join(f.dir, "noisy"), nil, 0o600))
	snapshot := f.inspect(100, 7)
	shot := Request{Action: "screenshot", PID: 100, Window: 7}
	res := f.act(shot)
	if len(res.PNG) == 0 || len(res.PNG) > MaxScreenshot {
		t.Fatalf("screenshot is %d bytes", len(res.PNG))
	}
	if _, err := png.Decode(bytes.NewReader(res.PNG)); err != nil {
		t.Fatal(err)
	}
	f.act(Request{Action: "click", Element: snapshot + ":0"})

	for name, reply := range map[string]string{
		"unproven frame": `{"screenshot_frame_valid":false,"screenshot_mime_type":"image/png","screenshot_png_b64":"iVBORw0KGgo="}`,
		"not a PNG":      `{"screenshot_frame_valid":true,"screenshot_mime_type":"image/png","screenshot_png_b64":"aGVsbG8="}`,
		"no image":       `{"screenshot_frame_valid":true}`,
	} {
		t.Run(name, func(t *testing.T) {
			f.reply("get_window_state", fakeReply{Stdout: reply})
			if res, err := f.driver.Act(t.Context(), shot); err == nil || res.PNG != nil {
				t.Errorf("accepted %d bytes", len(res.PNG))
			}
		})
	}
}

func TestDriverSeparatesRefusalFromUnknownOutcome(t *testing.T) {
	for name, tc := range map[string]struct {
		reply   fakeReply
		unknown bool
		want    string
	}{
		"refused":        {fakeReply{Exit: 1, Stdout: `{"effect":"refused","error":{"code":"window_not_key","hint":"SECRET"}}`}, false, "window_not_key"},
		"legacy refusal": {fakeReply{Exit: 1, Stdout: `{"status":"refused","refusal":{"code":"stale_element_token","message":"SECRET"}}`}, false, "stale_element_token"},
		"text error":     {fakeReply{Exit: 1, Stdout: `{"effect":"refused","code":"/Users/SECRET","error":"SECRET"}`}, false, "refused"},
		"not running":    {fakeReply{Exit: 1, Stderr: "Cua Driver daemon is not running on /Users/SECRET"}, false, "not running"},
		"partial":        {fakeReply{Stdout: `{"effect":"partial","code":"SECRET"}`}, true, ""},
		"no effect":      {fakeReply{Stdout: `{}`}, true, ""},
		"lost reply":     {fakeReply{Exit: 1, Stderr: "daemon request failed: SECRET"}, true, ""},
		"garbage":        {fakeReply{Stdout: "SECRET"}, true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := newDriverFixture(t)
			click := Request{Action: "click", Element: f.inspect(100, 7) + ":0"}
			f.reply("click", tc.reply)
			res, err := f.driver.Act(t.Context(), click)
			if err == nil || errors.Is(err, ErrUnknownOutcome) != tc.unknown || strings.Contains(err.Error(), "SECRET") {
				t.Fatalf("response %+v, error %v", res, err)
			}
			wantText(t, err.Error(), tc.want)
			if tc.unknown {
				f.refuse(click)
			}
			if n := len(f.calls("click")); n != 1 {
				t.Errorf("click sent %d times", n)
			}
		})
	}
}

func TestDriverDoesNotClaimUnconfirmedEffects(t *testing.T) {
	for effect, want := range map[string]string{"suspected_noop": "no effect", "unverifiable": "could not be verified"} {
		f := newDriverFixture(t)
		click := Request{Action: "click", Element: f.inspect(100, 7) + ":0"}
		f.reply("click", fakeReply{Stdout: fmt.Sprintf(`{"effect":%q}`, effect)})
		text := f.act(click).Text
		wantText(t, text, want)
		if strings.Contains(text, "confirmed") {
			t.Errorf("claimed success: %s", text)
		}
	}
}

func TestDriverKeepsTheResultWhenTheWindowCloses(t *testing.T) {
	f := newDriverFixture(t)
	click := Request{Action: "click", Element: f.inspect(100, 7) + ":0"}
	f.reply("get_window_state", fakeReply{Exit: 1, Stdout: `{"code":"window_id_not_found"}`})
	wantText(t, f.act(click).Text, "click: confirmed", "inspect again")
}

func TestDriverCancellation(t *testing.T) {
	for _, tool := range []string{"click", "launch_app"} {
		t.Run(tool, func(t *testing.T) {
			f := newDriverFixture(t)
			r := Request{Action: "launch", App: "Notes"}
			if tool == "click" {
				r = Request{Action: "click", Element: f.inspect(100, 7) + ":0"}
			}
			f.reply(tool, fakeReply{Hang: true})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { _, err := f.driver.Act(ctx, r); done <- err }()
			for deadline := time.Now().Add(10 * time.Second); len(f.calls(tool)) == 0; time.Sleep(10 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the action never reached the driver")
				}
			}
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) || !errors.Is(err, ErrUnknownOutcome) {
					t.Fatalf("error = %v", err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("cancellation did not stop the call")
			}
			if tool == "click" {
				f.refuse(r)
			}
		})
	}
}

func TestDriverReleaseEndsTheSession(t *testing.T) {
	f := newDriverFixture(t)
	check(t, f.driver.Release(t.Context()))
	snapshot := f.inspect(100, 7)
	f.reply("end_session", fakeReply{Exit: 1})
	if f.driver.Release(t.Context()) == nil {
		t.Error("a failed release was hidden")
	}
	check(t, f.driver.Release(t.Context()))
	f.refuse(Request{Action: "click", Element: snapshot + ":0"})
	f.inspect(100, 7)
	reads, ends := f.calls("get_window_state"), f.calls("end_session")
	if len(ends) != 1 || ends[0].Args["session"] != reads[0].Args["session"] {
		t.Errorf("ended %v", ends)
	}
	if first := reads[0].Args["session"]; first == "" || first == reads[1].Args["session"] {
		t.Error("two runs shared an automation session")
	}
}

func TestDriverBoundsAndExplainsTheTree(t *testing.T) {
	f := newDriverFixture(t)
	inspect := Request{Action: "inspect", PID: 100, Window: 7}
	tree, err := json.Marshal("[0] " + strings.Repeat("ü", maxDescription))
	check(t, err)
	f.reply("get_window_state", fakeReply{Stdout: fmt.Sprintf(`{"snapshot_id":"s00000001","tree_markdown":%s}`, tree)})
	text := f.act(inspect).Text
	if len(text) > maxDescription || !utf8.ValidString(text) {
		t.Errorf("description is %d bytes, valid UTF-8 %v", len(text), utf8.ValidString(text))
	}
	wantText(t, text, "truncated")
	f.reply("get_window_state", fakeReply{Stdout: `{"snapshot_id":"s00000002","tree_markdown":"","degraded":true,"degraded_reason":"screen_locked"}`})
	wantText(t, f.refuse(inspect), "screen_locked")
}

func TestNewDriverNeedsAnExecutable(t *testing.T) {
	for _, path := range []string{"", "cua-driver", t.TempDir(), filepath.Join(t.TempDir(), "missing")} {
		if _, err := NewDriver(path); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
}
