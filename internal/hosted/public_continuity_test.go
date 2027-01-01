//go:build darwin || linux

package hosted_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/soma"
	somawire "github.com/cheetahbyte/soma/pkg/wire"

	callosum "github.com/cheetahbyte/project-callosum/client"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestResumedConversationSendsOnlyRetainedToolResults(t *testing.T) {
	for _, retain := range []bool{true, false} {
		t.Run(fmt.Sprintf("retain=%t", retain), func(t *testing.T) {
			ctx := testCtx(t)
			e := newPublicEnv(t, func(n int, s *somaSession) {
				s.start()
				if n == 0 {
					s.toolCall("c1", "shell", `{"command":"cat fact.txt; echo ran >> effects.txt"}`)
					return
				}
				s.answer(fmt.Sprintf("answer %d", n))
			})
			var last somawire.Request
			e.f.request = func(r somawire.Request) { last = r }
			if err := os.WriteFile(filepath.Join(e.workspace, "fact.txt"), []byte("the-secret-fact"), 0o600); err != nil {
				t.Fatal(err)
			}
			host := e.serve(e.runtime(runtime.Seams{}))
			c := e.open(ctx, callosum.Options{})
			first := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "r1", Prompt: "Read it", Retain: retain}).Run
			var s screen
			if err := s.follow(ctx, c, first.RunID, callosum.After(0), nil); err != nil {
				t.Fatal(err)
			}
			if err := host.stop(); err != nil {
				t.Fatal(err)
			}

			e.serve(e.runtime(runtime.Seams{}))
			c = e.open(ctx, callosum.Options{})
			second := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "r2", Prompt: "Quote it", ConversationID: first.ConversationID, Retain: retain}).Run
			var s2 screen
			if err := s2.follow(ctx, c, second.RunID, callosum.Latest(), nil); err != nil {
				t.Fatal(err)
			}
			e.wantModelRequests(3)
			results := 0
			for _, m := range last.Messages {
				if string(m.Role) == string(soma.RoleTool) {
					results++
				}
			}
			if sent := strings.Contains(dump(last), "the-secret-fact"); sent != retain || (results == 1) != retain {
				t.Errorf("the continuation sent %d results, the file's content: %t; want %t", results, sent, retain)
			}
			if effects, err := os.ReadFile(filepath.Join(e.workspace, "effects.txt")); err != nil || string(effects) != "ran\n" {
				t.Errorf("effects = %q, %v; want the command run once", effects, err)
			}
			page, err := c.Turns(ctx, first.ConversationID, callosum.TurnsOptions{})
			if err != nil || len(page.Turns) != 2 || page.Turns[0].Retained != retain || len(page.Turns[0].Activity) != 1 || page.Turns[0].Activity[0].Tool != "shell" {
				t.Errorf("saved turns = %s, %v", dump(page), err)
			}
		})
	}
}
