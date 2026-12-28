//go:build preview

package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestFilesPreviewShowsEveryAttachedFile(t *testing.T) {
	root, err := os.MkdirTemp("../..", ".demo-") //nolint:usetesting // A long generated temp path exceeds the macOS socket limit.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	dir, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(dir, "Voice Notes")
	if err = os.Mkdir(project, 0o700); err != nil {
		t.Fatal(err)
	}
	dataDir, err := seedFiles(dir, project)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(previewModel(make(chan struct{})))
	t.Cleanup(server.Close)
	env := map[string]string{"SOMA_URL": server.URL, "SOMA_TOKEN": "preview", "SOMA_UPSTREAM": "local", "SOMA_MODEL": "Demo"}
	back := &backend{home: dir, dataDir: dataDir, environment: func(key string) string { return env[key] }}
	f := &fixture{t: t, home: dataDir, project: project, config: filepath.Join(dir, "preview.json"), back: back}
	f.serve(project)
	w := f.open()
	w.send(previewFilesPrompt)
	w.shows("Starting the recognizer early")
	w.shows("Enlarge latency-chart.png")
	w.shows("Preview latency-report.pdf")
	w.shows("Preview measurements.csv")
	w.snapshot("demo-files")
	w.click("Enlarge latency-chart.png")
	w.shows("Close image")
	w.snapshot("demo-files-enlarged")
}
