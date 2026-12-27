//go:build preview

package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cheetahbyte/soma/pkg/wire"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/jobs"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const (
	previewEventMark = "An external event matched a rule"
	previewThought   = 1500 * time.Millisecond
	previewDuty      = "Find out why a build failed and suggest a fix"
	previewCheck     = `#!/bin/sh
if ! grep -q '"max_minutes": 10' limits.json; then
    echo "FAIL: recordings must be allowed to run for 10 minutes"
    exit 1
fi
`
	previewLimits = "{\n  \"max_minutes\": 5\n}\n"
)

// investigate scripts the assistant of the events demo. It reads the two files
// of the failed check with its real tools before it answers.
func investigate(messages []string) string {
	read := func(id, path, text string) string {
		return fmt.Sprintf(`{"role":"assistant","blocks":[{"type":"text","text":%q},{"type":"tool_call","callId":%q,"name":"read","args":{"path":%q}}],"stopReason":"tool_calls"}`, text, id, path)
	}
	switch last := messages[len(messages)-1]; {
	case strings.Contains(last, previewEventMark):
		return read("check", "check.sh", "The build failed. I'll read what it checks.")
	case strings.Contains(last, "grep -q"):
		return read("limits", "limits.json", "It expects a limit of 10 minutes. Now the configured value.")
	case strings.Contains(last, "max_minutes"):
		answer, _ := json.Marshal("**The recording limit is too low.** `check.sh` requires `max_minutes` to be 10, but `limits.json` sets it to 5.\n\n**Suggested fix:** change `max_minutes` to 10 in `limits.json`, then run the build again.\n\nI changed nothing. The decision about the limit is yours.")
		return fmt.Sprintf(`{"role":"assistant","blocks":[{"type":"text","text":%s}],"stopReason":"stop"}`, answer)
	}
	return ""
}

func eventsModel(next http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if build, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/builds/")); err == nil {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = fmt.Fprintf(w, "Voice Notes, build %d (simulated)\n\n$ sh check.sh\nFAIL: recordings must be allowed to run for 10 minutes\nexit status 1\n", build)
			return
		}
		if r.URL.Path != "/v1/stream" {
			next.ServeHTTP(w, r)
			return
		}
		var body bytes.Buffer
		var req wire.StreamRequest
		if _, err := body.ReadFrom(r.Body); err != nil || json.Unmarshal(body.Bytes(), &req) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var messages []string
		for _, m := range req.Request.Messages {
			var text strings.Builder
			for _, block := range m.Blocks {
				text.WriteString(block.Text)
			}
			messages = append(messages, text.String())
		}
		if len(messages) > 0 && strings.Contains(messages[0], previewEventMark) {
			if reply := investigate(messages); reply != "" {
				select {
				case <-time.After(previewThought):
				case <-r.Context().Done():
					return
				}
				w.Header().Set("Content-Type", "application/x-ndjson")
				w.Header().Set(wire.HeaderProtocol, "2")
				_, _ = fmt.Fprintf(w, "{\"stream\":\"s\"}\n{\"done\":true,\"message\":%s}\n", reply)
				return
			}
		}
		r.Body = io.NopCloser(&body)
		next.ServeHTTP(w, r)
	}
}

// eventsDemo stands in for the outside world: a CI service that sends signed
// webhooks to the real listener, and a real local job that fails.
type eventsDemo struct {
	ctx     context.Context //nolint:containedctx // The lifetime of the demo, which outlives every click.
	back    *backend
	project string
	pages   string
	secret  []byte
	address string
	jobs    *jobs.Manager
	work    sync.WaitGroup

	builds   int
	sent     []byte
	repeats  *ui.Signal[bool]
	status   *ui.Signal[string]
	shown    *ui.Signal[*app]
	open     func() *app
	stopOpen func()
}

func seedEvents(ctx context.Context, b *backend, project string) error {
	for name, text := range map[string]string{"check.sh": previewCheck, "limits.json": previewLimits} {
		if err := os.WriteFile(filepath.Join(project, name), []byte(text), 0o600); err != nil {
			return err
		}
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}, {"commit", "-qm", "Voice Notes"}} {
		if err := previewGit(ctx, project, args...); err != nil {
			return err
		}
	}
	assistant, err := b.runtime(b.home).CreateAssistant(ctx, "Mira")
	if err != nil {
		return err
	}
	rt := b.runtime(project)
	duty, err := rt.Assign(ctx, assistant.ID, previewDuty)
	if err != nil {
		return err
	}
	_, err = rt.AddEventRule(ctx, duty.ID, runtime.EventRuleOptions{Sources: []string{sourceCI, runtime.EventSourceJob}, Kind: runtime.EventBuildFailed})
	return err
}

func startEventsDemo(ctx context.Context, b *backend, project, pages string, open func(context.Context) *app) (*eventsDemo, func(), error) {
	ctx, cancel := context.WithCancel(ctx)
	manager, err := runtime.OpenJobs(ctx, b.dataDir)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	d := &eventsDemo{
		ctx: ctx, back: b, project: project, pages: pages, secret: []byte("local-demo-secret-that-protects-nothing"), jobs: manager,
		builds: 41, repeats: ui.NewSignal(false), status: ui.NewSignal("Nothing sent yet"),
	}
	ready, failed := make(chan string, 1), make(chan error, 1)
	d.work.Go(func() {
		failed <- b.runtime(project).ServeWebhooks(ctx, "127.0.0.1:0", []runtime.WebhookSource{{Name: sourceCI, Secret: d.secret}}, runtime.EventOptions{}, func(address string) { ready <- address })
	})
	d.open = func() *app {
		appCtx, stop := context.WithCancel(ctx)
		d.stopOpen = stop
		return open(appCtx)
	}
	stop := func() {
		cancel()
		d.work.Wait()
		if d.shown != nil {
			d.shown.Peek().close()
		}
		if closeErr := manager.Close(); closeErr != nil {
			_, _ = fmt.Fprintln(os.Stderr, closeErr)
		}
	}
	select {
	case d.address = <-ready:
	case err = <-failed:
		stop()
		return nil, nil, fmt.Errorf("the demo listener did not start: %w", err)
	}
	d.shown = ui.NewSignal(d.open())
	return d, stop, nil
}

func (d *eventsDemo) failCI() {
	d.builds++
	name := strconv.Itoa(d.builds)
	d.sent, _ = json.Marshal(map[string]string{
		"kind": runtime.EventBuildFailed, "subject": "main", "key": "build-" + name, "link": d.pages + "/builds/" + name,
		"summary": "Build " + name + " failed: recordings must be allowed to run for 10 minutes",
	})
	d.repeats.Set(true)
	d.send("Build " + name)
}

func (d *eventsDemo) send(name string) {
	body := d.sent
	d.start(name+" sent as a signed webhook", func() (string, error) {
		at := strconv.FormatInt(time.Now().Unix(), 10)
		mac := hmac.New(sha256.New, d.secret)
		_, _ = mac.Write([]byte(at + "."))
		_, _ = mac.Write(body)
		req, err := http.NewRequestWithContext(d.ctx, http.MethodPost, "http://"+d.address+"/events/"+sourceCI, bytes.NewReader(body))
		if err != nil {
			return "", err
		}
		req.Header.Set("X-Callosum-Timestamp", at)
		req.Header.Set("X-Callosum-Signature", hex.EncodeToString(mac.Sum(nil)))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return "", err
		}
		defer func() { _ = res.Body.Close() }()
		var answer struct {
			Dispositions []string
			Error        string
		}
		if err = json.NewDecoder(res.Body).Decode(&answer); err != nil {
			return "", err
		}
		if answer.Error != "" {
			return "", errors.New(answer.Error)
		}
		return name + ": the listener answered " + strings.Join(answer.Dispositions, ", "), nil
	})
}

func (d *eventsDemo) failJob() {
	d.builds++
	name := fmt.Sprintf("local-build-%d", d.builds)
	d.start("Running sh check.sh as "+name, func() (string, error) {
		job, _, err := d.jobs.StartOnce(d.ctx, name, jobs.Request{Workspace: d.project, Command: []string{"/bin/sh", "check.sh"}})
		if err != nil {
			return "", err
		}
		got, err := d.back.runtime(d.project).WatchBuildJob(d.ctx, job.ID, runtime.EventOptions{})
		if err != nil {
			return "", err
		}
		if len(got) == 0 {
			return name + " passed, so there is no event", nil
		}
		return name + ": " + got[0].Disposition, nil
	})
}

func (d *eventsDemo) start(status string, work func() (string, error)) {
	d.status.Set(status)
	window := ui.Current()
	d.work.Go(func() {
		result, err := work()
		if d.ctx.Err() != nil {
			return
		}
		window.Post(func() {
			if err != nil {
				result = "Could not simulate this: " + err.Error()
			}
			d.status.Set(result)
			d.shown.Peek().refresh()
		})
	})
}

// reopen replaces the app with one that knows only what was saved.
func (d *eventsDemo) reopen() {
	old := d.shown.Peek()
	d.stopOpen()
	d.shown.Set(d.open())
	old.close()
	d.status.Set("Reopened from the saved data")
}

func (d *eventsDemo) view() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.DynamicOn(d.shown.Get, func(a *app) {
				a.view()
				a.ui.Post(func() { a.show(a.automations) })
			})
		})
		ui.Row().Label("Demo controls").Style(s.Width(s.Fill), s.Height(44), s.NoShrink(true), s.Padding(0, 16), s.Gap(8), s.Align(s.Center), s.Background(colStrip), s.BorderWidth(1, 0, 0, 0), s.BorderColor(colBorder), s.TextColor(colText)).Children(func() {
			ui.Text("Demo").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.Margin(0, 6, 0, 0))
			overviewButton("Fail a CI build", "Fail a CI build", d.failCI)
			overviewButton("Send it again", "Send it again", func() { d.send("The same build") }).Disabled(func() bool { return !d.repeats.Get() })
			overviewButton("Fail a local build", "Fail a local build", d.failJob)
			overviewButton("Reopen app", "Reopen app", d.reopen)
			ui.Text(d.status).TooltipTruncated().Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.TextColor(colMuted), s.SingleLine(true))
		})
	})
}

func previewEvents() error {
	root, err := os.MkdirTemp(".", ".live-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(root) }()
	dir, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	project := filepath.Join(dir, "Voice Notes")
	if err = os.Mkdir(project, 0o700); err != nil {
		return err
	}
	server := httptest.NewServer(eventsModel(previewModel(nil)))
	defer server.Close()
	env := map[string]string{"SOMA_URL": server.URL, "SOMA_TOKEN": "preview", "SOMA_UPSTREAM": "local", "SOMA_MODEL": "Demo"}
	back := &backend{dataDir: dir, home: dir, environment: func(k string) string { return env[k] }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err = seedEvents(ctx, back, project); err != nil {
		return err
	}
	for _, path := range []string{project, dir} {
		stop, serveErr := previewHost(ctx, back, path)
		if serveErr != nil {
			return serveErr
		}
		defer stop()
	}
	demo, stop, err := startEventsDemo(ctx, back, project, server.URL, func(ctx context.Context) *app {
		a := newApp(ctx, back, &config{path: filepath.Join(dir, "preview.json"), Project: project, Projects: []string{project}, Appearance: "dark", AssistantModels: map[string]modelChoice{}, Seen: map[string]string{}, MenuBar: &menuBarConfig{}})
		a.system.openURL = func(url string) { _ = mygo.Shell.OpenExternal(url) }
		return a
	})
	if err != nil {
		return err
	}
	defer stop()
	mygo.Theme.SetSource(mygo.ThemeSource("dark"))
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{Title: "Callosum · Automations demo", Width: 1480, Height: 900, MinWidth: 920, MinHeight: 600, TitleBarStyle: mygo.TitleBarHiddenInset, TitleBarHeight: topBarHeight, Vibrancy: mygo.VibrancySidebar, Content: ui.View(demo.view)})
	})
	return mygo.App.Run()
}
