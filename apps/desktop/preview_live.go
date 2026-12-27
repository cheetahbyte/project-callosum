//go:build preview

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cheetahbyte/soma/pkg/wire"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
)

const previewPlan = "Reduce dictation latency"
const previewRun = "Run the benchmark on 100 voice notes."
const previewQueue = "Write a short release note with the results."

func previewModel(done <-chan struct{}) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(wire.HeaderProtocol, "2")
		switch r.URL.Path {
		case "/v1/upstreams":
			_, _ = fmt.Fprint(w, `{"upstreams":["local"]}`)
		case "/v1/info":
			_, _ = fmt.Fprint(w, `{"models":[{"id":"Demo"}]}`)
		case "/v1/stream":
			var req wire.StreamRequest
			if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Request.Messages) == 0 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			var text string
			for _, b := range req.Request.Messages[len(req.Request.Messages)-1].Blocks {
				text += b.Text
			}
			var reply string
			switch {
			case len(req.Request.Tools) == 0:
				reply = "**The recognizer starts too late.** Today it loads after you stop talking. Starting it when recording begins hides most of that delay.\n\nThe main chat is still running its benchmark. This side chat can discuss the plan, but it can’t change files or steer the run."
				if strings.Contains(strings.ToLower(text), "privacy") {
					reply = "The sample runs entirely on device. Warming the recognizer doesn’t require recording extra audio or sending anything to a server."
				}
			case text == previewPlan:
				reply = "## Where the delay comes from\n\nIn this sample, the first word takes **840 ms** to appear after you stop talking. More than half of that time goes into loading the recognizer.\n\n| Stage | Current | Proposed |\n| --- | --- | --- |\n| Load recognizer | 480 ms | 20 ms |\n| Transcribe | 290 ms | 290 ms |\n| Format text | 70 ms | 70 ms |\n\n### Start warming up when recording begins\n\nThat brings the estimate down to **380 ms** without changing the model. Let’s check it against short and long voice notes.\n\n**Local demo** · Ask about privacy on the right, queue a task with **⌥ Return**, or press **⌘ ⇧ F** to finish the benchmark and run the queue."
			case text == previewRun:
				select {
				case <-r.Context().Done():
					return
				case <-done:
				}
				reply = "**Benchmark complete** · Across 100 simulated recordings, median latency dropped from 840 ms to 392 ms."
			case text == "Add keyboard shortcuts for recording":
				reply = "Added **⌘ R** to start a recording and **Esc** to cancel. Merged into `main`. The workspace can be archived after the grace period."
			case text == "Review the offline export draft":
				reply = "I left the draft in `export.md`. The format is still undecided, so the file is uncommitted. Cleanup will leave it alone."
			case text == previewQueue:
				reply = "**Faster dictation**\n\nYour words now appear about twice as fast after you finish speaking, with the same on-device privacy."
			default:
				reply = "**Demo turn complete.** This reply came from the local simulator. No files were edited."
			}
			w.Header().Set("Content-Type", "application/x-ndjson")
			data, _ := json.Marshal(reply)
			_, _ = fmt.Fprintf(w, "{\"stream\":\"s\"}\n{\"done\":true,\"message\":{\"role\":\"assistant\",\"blocks\":[{\"type\":\"text\",\"text\":%s}],\"stopReason\":\"stop\"}}\n", data)
		default:
			_, _ = fmt.Fprint(w, "{}")
		}
	}
}

func livePreview(workspaces bool) error {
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
	if err = os.Mkdir(project, 0700); err != nil {
		return err
	}
	done := make(chan struct{})
	server := httptest.NewServer(previewModel(done))
	defer server.Close()
	env := map[string]string{"SOMA_URL": server.URL, "SOMA_TOKEN": "preview", "SOMA_UPSTREAM": "local", "SOMA_MODEL": "Demo"}
	back := &backend{dataDir: dir, home: dir, environment: func(k string) string { return env[k] }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	title := "Callosum · Live demo"
	if workspaces {
		title = "Callosum · Workspace demo"
		if err = seedWorkspaces(ctx, back, project); err != nil {
			return err
		}
	}
	socket, err := client.SocketPath(dir, project)
	if err != nil {
		return err
	}
	host, err := hosted.Listen(hosted.Options{SocketPath: socket, DataDir: dir, Runtime: back.runtime(project)})
	if err != nil {
		return err
	}
	stopped := make(chan error, 1)
	go func() { stopped <- host.Serve(ctx) }()
	if workspaces {
		if err = startWorkspaceBenchmark(ctx, back, project); err != nil {
			cancel()
			return errors.Join(err, <-stopped)
		}
	}
	a := newApp(ctx, back, &config{path: filepath.Join(dir, "preview.json"), Project: project, Projects: []string{project}, Appearance: "dark", AssistantModels: map[string]modelChoice{}, Seen: map[string]string{}, MenuBar: &menuBarConfig{}})
	defer a.close()
	mygo.Theme.SetSource(mygo.ThemeSource("dark"))
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{Title: title, Width: 1480, Height: 900, MinWidth: 920, MinHeight: 600, TitleBarStyle: mygo.TitleBarHiddenInset, TitleBarHeight: topBarHeight, Vibrancy: mygo.VibrancySidebar, Content: ui.View(func() {
			a.view()
			ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyF, func() {
				select {
				case <-done:
				default:
					close(done)
				}
			})
			a.ui.Post(func() {
				if workspaces {
					a.showOverview(project)
					return
				}
				startPreview(a)
			})
		})})
	})
	err = mygo.App.Run()
	cancel()
	if serveErr := <-stopped; serveErr != nil {
		return serveErr
	}
	return err
}

func startPreview(a *app) {
	c := a.current.Peek()
	c.draft.Set(previewPlan)
	a.submit(c)
	stage := 0
	var advance func()
	advance = func() {
		if c != a.current.Peek() || c.problem.Peek() != "" || c.draft.Peek() != "" {
			return
		}
		t := c.live.Peek()
		switch {
		case stage == 0 && t == nil:
			stage++
			c.draft.Set(previewRun)
			a.submit(c)
		case stage == 1 && t != nil && t.runID != "":
			c.draft.Set(previewQueue)
			a.optionEnter(c)
			a.openSide(c, "")
			return
		}
		a.ui.After(80*time.Millisecond, advance)
	}
	a.ui.After(80*time.Millisecond, advance)
}
