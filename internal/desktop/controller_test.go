package desktop

import (
	"context"

	"testing"
	"time"
)

type testDriver struct {
	active             string
	launches, releases int
	waiting            chan struct{}
}

func (d *testDriver) Act(ctx context.Context, r Request) (Response, error) {
	if r.Action == "launch" {
		d.launches++
		d.active = r.App
	}
	if r.Action == "click" {
		close(d.waiting)
		<-ctx.Done()
		return Response{}, ctx.Err()
	}
	return Response{Text: d.active}, nil
}
func (d *testDriver) Release(context.Context) error { d.releases++; d.active = ""; return nil }

func TestDesktopExclusiveAcrossRuntimes(t *testing.T) {
	d := &testDriver{}
	g := NewController(d)
	ctx := t.Context()
	launch := Request{Action: "launch", Run: "same-id", App: "Demo.app"}
	if _, err := g.Handle(ctx, "mac", launch); err != nil {
		t.Fatal(err)
	}
	for _, r := range []Request{launch, {Action: "inspect", Run: launch.Run}, {Action: "release", Run: launch.Run}} {
		if _, err := g.Handle(ctx, "linux", r); err == nil {
			t.Errorf("other pairing allowed %s", r.Action)
		}
	}
	if _, err := g.Handle(ctx, "mac", Request{Action: "inspect", Run: "other"}); err == nil {
		t.Error("different run took control")
	}
	if v, err := g.Handle(ctx, "mac", Request{Action: "inspect", Run: launch.Run}); err != nil || v.Text != "Demo.app" {
		t.Fatalf("owner: %+v %v", v, err)
	}
	g.Disconnect("linux")
	if d.releases != 0 {
		t.Fatal("wrong owner released")
	}
	g.Disconnect("mac")
	if _, err := g.Handle(ctx, "linux", launch); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Handle(ctx, "linux", Request{Action: "release", Run: launch.Run}); err != nil {
		t.Fatal(err)
	}
	if d.launches != 2 || d.releases != 2 {
		t.Fatalf("driver %+v", d)
	}
}

func TestDesktopCancelAndBusy(t *testing.T) {
	d := &testDriver{waiting: make(chan struct{})}
	g := NewController(d)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	launch := Request{Action: "launch", Run: "1", App: "Demo.app"}
	if _, err := g.Handle(ctx, "a", launch); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := g.Handle(ctx, "a", Request{Action: "click", Run: "1", Element: "e"}); done <- err }()
	select {
	case <-d.waiting:
	case <-ctx.Done():
		t.Fatal("click never reached driver")
	}
	if _, err := g.Handle(ctx, "b", launch); err == nil || ctx.Err() != nil {
		t.Fatal("must refuse immediately when busy")
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatal("cancellation reported success")
	}
	g.Disconnect("a")
	if _, err := g.Handle(t.Context(), "b", launch); err != nil {
		t.Fatal(err)
	}
	g.Disconnect("b")
}

func TestDesktopStartsWithExistingWindows(t *testing.T) {
	d := &testDriver{}
	g := NewController(d)
	defer g.Disconnect("owner")
	if _, err := g.Handle(t.Context(), "owner", Request{Action: "windows", Run: "r", PID: 1}); err != nil {
		t.Fatal(err)
	}
	if d.launches != 0 {
		t.Fatal("opening a window list should not launch anything")
	}
}
