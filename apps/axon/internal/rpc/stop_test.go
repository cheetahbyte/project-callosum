package rpc

import (
	"fmt"
	"testing"

	"github.com/cheetahbyte/axon/internal/session"
)

func TestAbortIsSavedApartFromShutdown(t *testing.T) {
	for _, abort := range []bool{true, false} {
		t.Run(map[bool]string{true: "abort", false: "shutdown"}[abort], func(t *testing.T) {
			t.Setenv("AXON_HOME", t.TempDir())
			g := gateProvider{make(chan struct{}, 1), make(chan struct{})}
			p, s := submissionDriver(t, nil, g)
			p.hello()
			f := &frames{p: p}
			op := f.result(p.request("prompt", `{"text":"hi"}`))["operation_id"].(string)
			f.event("committed")
			<-g.started
			if abort {
				f.result(p.request("abort", fmt.Sprintf(`{"operation_id":%q}`, op)))
				if fin := f.typ("operation_finished"); fin["outcome"] != "aborted" {
					t.Fatalf("finished = %v", fin)
				}
				if st := f.result(p.request("state", `{}`)); st["aborted"] != true || st["interrupted"] != false {
					t.Fatalf("state after abort = %v", st)
				}
			}
			// Shutdown cancels the running prompt, so its events may come first.
			f.result(p.request("shutdown", `{}`))
			p.exit(nil)

			l, err := session.Open(s.Log.Path())
			if err != nil {
				t.Fatal(err)
			}
			if l.Aborted() != abort || l.Interrupted() == abort {
				t.Fatalf("reopened: aborted %v, interrupted %v", l.Aborted(), l.Interrupted())
			}
		})
	}
}
