//go:build darwin || linux

package hosted_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	somawire "github.com/cheetahbyte/soma/pkg/wire"

	callosum "github.com/cheetahbyte/project-callosum/client"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestPublicContextUsageSeparatesByteLimitFromTokenWindow(t *testing.T) {
	ctx := testCtx(t)
	e := newPublicEnv(t, func(_ int, s *somaSession) {
		s.start()
		s.answer("done")
	})
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/info" {
			e.f.srv.Config.Handler.ServeHTTP(w, r)
			return
		}
		w.Header().Set(somawire.HeaderProtocol, "2")
		_, _ = fmt.Fprint(w, `{"models":[{"id":"test-model","thinking":["high"],"contextWindow":200000}]}`)
	}))
	t.Cleanup(gateway.Close)
	env := map[string]string{"SOMA_URL": gateway.URL, "SOMA_TOKEN": somaToken, "SOMA_UPSTREAM": "scripted", "SOMA_MODEL": "test-model"}
	start := func() *testHost {
		return e.serve(runtime.New(runtime.Options{
			DataDir: e.dataDir, Workspace: e.workspace, Environment: func(key string) string { return env[key] },
		}))
	}
	host := start()
	c := e.open(ctx, callosum.Options{})
	run := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "r1", Prompt: "hello", Effort: "high"}).Run
	var s screen
	if err := s.follow(ctx, c, run.RunID, callosum.Latest(), nil); err != nil {
		t.Fatal(err)
	}
	check := func(c *callosum.Client) {
		t.Helper()
		usage, err := c.ContextUsage(ctx, run.ConversationID)
		if err != nil || usage.Limit != 150000 || usage.WindowTokens != 200000 || usage.Bytes != len("hello")+len("done") {
			t.Fatalf("context = %s, %v", dump(usage), err)
		}
	}
	check(c)
	if err := host.stop(); err != nil {
		t.Fatal(err)
	}
	gateway.Close()
	start()
	check(e.open(ctx, callosum.Options{}))
}
