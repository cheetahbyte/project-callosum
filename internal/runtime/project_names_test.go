package runtime_test

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestRemovedCheckoutsKeepTheirProjectName(t *testing.T) {
	_, kept, data := host(t, runtime.Seams{})
	gateway := newCatalogGateway(t, func(int, wire.Request) string { return answer("Done") }, http.NotFound)
	checkout := func(name string) string {
		dir := filepath.Join(data, "workspaces", name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		dir, err := filepath.EvalSymlinks(dir)
		if err != nil {
			t.Fatal(err)
		}
		return dir
	}
	recorded, unrecorded, elsewhere := checkout("nfr2y7qj4zrk"), checkout("s5nh2d7notha"), filepath.Join(t.TempDir(), "notes")
	if err := os.Mkdir(elsewhere, 0o700); err != nil {
		t.Fatal(err)
	}
	elsewhere, err := filepath.EvalSymlinks(elsewhere)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{kept, recorded, unrecorded, elsewhere} {
		lifeComplete(t, reopen(data, dir), runtime.Request{Model: gateway.model(), Prompt: "Work here", RequestID: filepath.Base(dir)})
	}
	if _, err = reopen(data, recorded).CreateProject(t.Context(), "callosum"); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{recorded, unrecorded, elsewhere} {
		if err = os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	view, err := reopen(data, kept).ReadProjectThreads(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, thread := range view.Threads {
		got[thread.Workspace] = thread.Project
	}
	for dir, want := range map[string]string{kept: filepath.Base(kept), recorded: "callosum", unrecorded: "", elsewhere: "notes"} {
		if name, ok := got[dir]; !ok || name != want {
			t.Errorf("%s is named %q, want %q", dir, name, want)
		}
	}
	page, err := reopen(data, kept).ReadThreadsPage(t.Context(), recorded, 0, 10)
	if err != nil || len(page.Threads) != 1 || page.Threads[0].Project != "callosum" {
		t.Fatalf("page = %+v, err = %v", page, err)
	}
}

func TestCheckoutsOfOneRepositoryShareAProject(t *testing.T) {
	_, main, data := host(t, runtime.Seams{})
	gateway := newCatalogGateway(t, func(int, wire.Request) string { return answer("Done") }, http.NotFound)
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	linked, namesake := filepath.Join(parent, "linked"), filepath.Join(parent, filepath.Base(main))
	fixtureGit(t, main, "init", "-q", "-b", "main")
	fixtureGit(t, main, "commit", "-q", "--allow-empty", "-m", "first")
	fixtureGit(t, main, "worktree", "add", "-q", "--detach", linked)
	if err = os.Mkdir(namesake, 0o700); err != nil {
		t.Fatal(err)
	}
	for i, dir := range []string{main, linked, namesake} {
		lifeComplete(t, reopen(data, dir), runtime.Request{Model: gateway.model(), Prompt: "Work here", RequestID: string(rune('a' + i))})
	}
	read := func() map[string]runtime.ProjectThreadItem {
		t.Helper()
		view, readErr := reopen(data, main).ReadProjectThreads(t.Context())
		if readErr != nil || len(view.Threads) != 3 {
			t.Fatalf("threads = %+v, %v", view.Threads, readErr)
		}
		got := map[string]runtime.ProjectThreadItem{}
		for _, thread := range view.Threads {
			got[thread.Workspace] = thread
		}
		return got
	}
	got := read()
	if id := got[main].ProjectID; id == "" || got[linked].ProjectID != id || got[namesake].ProjectID == id || got[namesake].Project != got[main].Project {
		t.Errorf("unregistered projects = %+v", got)
	}
	project, err := reopen(data, main).CreateProject(t.Context(), "registered")
	if err != nil {
		t.Fatal(err)
	}
	got = read()
	for _, dir := range []string{main, linked} {
		if got[dir].ProjectID != project.ID || got[dir].Project != "registered" {
			t.Errorf("%s = %+v", dir, got[dir])
		}
	}
}
