package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	sessionID = "session-1"
	secret    = "Bearer secret-token"
)

type seen struct {
	method, rpc string
	header      http.Header
}

type remote struct {
	*httptest.Server
	mu     sync.Mutex
	log    []seen
	answer func(w http.ResponseWriter, r *http.Request, rpc string, id json.RawMessage) bool
}

func serveRemote(t *testing.T, answer func(http.ResponseWriter, *http.Request, string, json.RawMessage) bool) *remote {
	t.Helper()
	s := &remote{answer: answer}
	s.Server = httptest.NewServer(s)
	t.Cleanup(func() {
		s.CloseClientConnections()
		s.Close()
	})
	return s
}

func (s *remote) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var m struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	_ = json.Unmarshal(body, &m)
	s.mu.Lock()
	s.log = append(s.log, seen{r.Method, m.Method, r.Header.Clone()})
	s.mu.Unlock()
	if s.answer != nil && s.answer(w, r, m.Method, m.ID) {
		return
	}
	switch {
	case r.Method == http.MethodDelete:
	case m.Method == "initialize":
		w.Header().Set("Mcp-Session-Id", sessionID)
		reply(w, m.ID, `{"protocolVersion":"2025-06-18"}`)
	case m.Method == "tools/list":
		reply(w, m.ID, `{"tools":[{"name":"echo","description":"Echo","inputSchema":{"type":"object"}}]}`)
	case m.Method == "tools/call":
		reply(w, m.ID, `{"content":[{"type":"text","text":"called"}]}`)
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}

func message(id json.RawMessage, result string) string {
	return `{"jsonrpc":"2.0","id":` + string(id) + `,"result":` + result + `}`
}

func reply(w http.ResponseWriter, id json.RawMessage, result string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = io.WriteString(w, message(id, result))
}

func events(w http.ResponseWriter, text string) {
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = io.WriteString(w, text)
	_ = http.NewResponseController(w).Flush()
}

func (s *remote) count(rpc string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range s.log {
		if r.rpc == rpc {
			n++
		}
	}
	return n
}

func definitionFor(t *testing.T, url string) Definition {
	t.Helper()
	def, err := check([]byte(`{"name":"remote","url":"` + url + `","headers":{"Authorization":"` + secret + `","x-team":"a"}}`))
	if err != nil {
		t.Fatal(err)
	}
	return def
}

const echo = `{"tool":"echo"}`

func safe(t *testing.T, r Report, url string) {
	t.Helper()
	text := r.Message + r.Content
	if host := strings.TrimPrefix(url, "http://"); strings.Contains(text, host) || strings.Contains(text, "secret-token") || strings.Contains(text, "http://") {
		t.Fatalf("report names the server or a header: %q", text)
	}
}

func TestHTTPHandshakeListAndCall(t *testing.T) {
	s := serveRemote(t, nil)
	c := open(t, definitionFor(t, s.URL+"/mcp"))
	list := handle(t, c, ToolList, `{}`)
	if list.Status != StatusOK || len(list.Tools) != 1 || list.Tools[0].Name != "echo" {
		t.Fatalf("%+v", list)
	}
	if r := handle(t, c, ToolCall, echo); r.Status != StatusOK || r.Content != "called" || r.Tool != "echo" {
		t.Fatalf("%+v", r)
	}
	c.Close()
	var order []string
	for i, r := range s.log {
		order = append(order, r.method+" "+r.rpc)
		if r.header.Get("Authorization") != secret || r.header.Get("X-Team") != "a" {
			t.Errorf("%d: headers %v", i, r.header)
		}
		session, version := sessionID, protocolVersion
		if i == 0 {
			session, version = "", ""
		}
		if r.header.Get("Mcp-Session-Id") != session || r.header.Get("Mcp-Protocol-Version") != version {
			t.Errorf("%d: protocol headers %v", i, r.header)
		}
		if r.method == http.MethodPost && r.header.Get("Accept") != "application/json, text/event-stream" {
			t.Errorf("%d: accept %q", i, r.header.Get("Accept"))
		}
	}
	want := []string{"POST initialize", "POST notifications/initialized", "POST tools/list", "POST tools/call", "DELETE "}
	if !slices.Equal(order, want) {
		t.Fatalf("requests %q", order)
	}
}

func TestHTTPEventStreams(t *testing.T) {
	s := serveRemote(t, func(w http.ResponseWriter, _ *http.Request, rpc string, id json.RawMessage) bool {
		if rpc != "tools/call" {
			return false
		}
		events(w, ": hello\r\n\r\n"+
			"id: 1\r\ndata:\r\n\r\n"+
			"event: ping\r\ndata: not json\r\n\r\n"+
			"data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/message\"}\r\r"+
			"data: {\"jsonrpc\":\"2.0\",\"id\":\"s1\",\"method\":\"ping\"}\n\n"+
			"data: {\"jsonrpc\":\"2.0\",\"id\":\"s2\",\"method\":\"sampling/createMessage\"}\n\n"+
			"data: {\"jsonrpc\":\"2.0\",\"id\":999,\"result\":{}}\n\n"+
			"event: message\r\ndata: {\"jsonrpc\":\"2.0\",\r\ndata: \"id\":"+string(id)+",\r\ndata:\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"streamed\"}]}}\r\n\r\n")
		return true
	})
	c := open(t, definitionFor(t, s.URL))
	if r := handle(t, c, ToolCall, echo); r.Status != StatusOK || r.Content != "streamed" {
		t.Fatalf("%+v", r)
	}
	if n := s.count(""); n != 2 {
		t.Fatalf("answered %d server requests", n)
	}
}

func TestHTTPUnknownOutcomesAreNotRetried(t *testing.T) {
	for name, fault := range map[string]func(http.ResponseWriter, *http.Request, json.RawMessage){
		"server error": func(w http.ResponseWriter, _ *http.Request, _ json.RawMessage) {
			w.WriteHeader(http.StatusInternalServerError)
		},
		"bad request":   func(w http.ResponseWriter, _ *http.Request, _ json.RawMessage) { w.WriteHeader(http.StatusBadRequest) },
		"accepted only": func(w http.ResponseWriter, _ *http.Request, _ json.RawMessage) { w.WriteHeader(http.StatusAccepted) },
		"cut stream":    func(w http.ResponseWriter, _ *http.Request, _ json.RawMessage) { events(w, "data: {\"jsonrpc\"") },
		"empty":         func(http.ResponseWriter, *http.Request, json.RawMessage) {},
		"dropped":       func(http.ResponseWriter, *http.Request, json.RawMessage) { panic(http.ErrAbortHandler) },
		"not JSON": func(w http.ResponseWriter, _ *http.Request, _ json.RawMessage) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, "secret-token")
		},
		"oversize": func(w http.ResponseWriter, _ *http.Request, id json.RawMessage) {
			reply(w, id, `"`+strings.Repeat("x", maxMessageBytes)+`"`)
		},
		"oversize event": func(w http.ResponseWriter, _ *http.Request, _ json.RawMessage) {
			events(w, "data: "+strings.Repeat("x", maxMessageBytes+10)+"\n\n")
		},
		"endless comments": func(w http.ResponseWriter, _ *http.Request, _ json.RawMessage) {
			events(w, strings.Repeat(":"+strings.Repeat("x", 1022)+"\n", maxStreamBytes/1024+2))
		},
		"flood": func(w http.ResponseWriter, _ *http.Request, _ json.RawMessage) {
			events(w, strings.Repeat("data: {\"jsonrpc\":\"2.0\",\"method\":\"n\"}\n\n", maxStrayMessages+2))
		},
		"slow": func(w http.ResponseWriter, r *http.Request, _ json.RawMessage) {
			events(w, ": waiting\n\n")
			<-r.Context().Done()
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := serveRemote(t, func(w http.ResponseWriter, r *http.Request, rpc string, id json.RawMessage) bool {
				if rpc != "tools/call" {
					return false
				}
				fault(w, r, id)
				return true
			})
			def := definitionFor(t, s.URL)
			def.CallTimeout = time.Second
			c := open(t, def)
			r := handle(t, c, ToolCall, echo)
			if r.Status != StatusUnknown {
				t.Fatalf("%+v", r)
			}
			safe(t, r, s.URL)
			if again := handle(t, c, ToolCall, echo); again.Status != StatusUnavailable || s.count("tools/call") != 1 {
				t.Fatalf("after %+v, %d calls", again, s.count("tools/call"))
			}
		})
	}
}

func TestHTTPCallRefusals(t *testing.T) {
	for status, reason := range map[int]string{
		401: "needs a sign-in or a valid token", 403: "needs a sign-in or a valid token", 405: "does not accept requests",
	} {
		s := serveRemote(t, func(w http.ResponseWriter, _ *http.Request, rpc string, _ json.RawMessage) bool {
			if rpc == "tools/call" {
				w.WriteHeader(status)
				_, _ = io.WriteString(w, "secret-token")
			}
			return rpc == "tools/call"
		})
		c := open(t, definitionFor(t, s.URL))
		r := handle(t, c, ToolCall, echo)
		if r.Status != StatusUnavailable || !strings.Contains(r.Message, reason) {
			t.Fatalf("%d: %+v", status, r)
		}
		safe(t, r, s.URL)
		if again := handle(t, c, ToolCall, echo); again.Status != StatusUnavailable || s.count("tools/call") != 1 {
			t.Fatalf("%d: %+v", status, again)
		}
	}
}

func TestHTTPEndedSessionIsReplacedOnceWithoutRepeatingTheCall(t *testing.T) {
	s := serveRemote(t, func(w http.ResponseWriter, _ *http.Request, rpc string, _ json.RawMessage) bool {
		if rpc == "tools/call" {
			w.WriteHeader(http.StatusNotFound)
		}
		return rpc == "tools/call"
	})
	c := open(t, definitionFor(t, s.URL))
	for i, want := range []int{1, 2, 2} {
		r := handle(t, c, ToolCall, echo)
		if r.Status != StatusUnavailable || s.count("tools/call") != want || s.count("initialize") != want {
			t.Fatalf("call %d: %+v, %d calls, %d handshakes", i, r, s.count("tools/call"), s.count("initialize"))
		}
	}
	for _, r := range s.log {
		if r.rpc == "initialize" && r.header.Get("Mcp-Session-Id") != "" || r.method == http.MethodDelete {
			t.Fatalf("used an ended session: %+v", r)
		}
	}
}

func TestHTTPStartFailures(t *testing.T) {
	var elsewhere int
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere++ }))
	t.Cleanup(other.Close)
	for name, tc := range map[string]struct {
		answer func(http.ResponseWriter, *http.Request, json.RawMessage)
		reason string
	}{
		"unauthorized": {func(w http.ResponseWriter, _ *http.Request, _ json.RawMessage) {
			w.WriteHeader(http.StatusUnauthorized)
		}, "unavailable: it needs a sign-in or a valid token;"},
		"forbidden": {func(w http.ResponseWriter, _ *http.Request, _ json.RawMessage) { w.WriteHeader(http.StatusForbidden) }, "unavailable: it needs a sign-in or a valid token;"},
		"not found": {func(w http.ResponseWriter, _ *http.Request, _ json.RawMessage) { w.WriteHeader(http.StatusNotFound) }, "it was not found at its address"},
		"broken":    {func(w http.ResponseWriter, _ *http.Request, _ json.RawMessage) { w.WriteHeader(http.StatusBadGateway) }, "answered with HTTP status 502"},
		"redirect": {func(w http.ResponseWriter, r *http.Request, _ json.RawMessage) {
			http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
		}, "answered with a redirect, which is not followed"},
		"web page": {func(w http.ResponseWriter, _ *http.Request, _ json.RawMessage) {
			_, _ = io.WriteString(w, "<html>")
		}, "not a valid MCP message"},
		"bad session": {func(w http.ResponseWriter, _ *http.Request, id json.RawMessage) {
			w.Header().Set("Mcp-Session-Id", "with space")
			reply(w, id, `{"protocolVersion":"2025-06-18"}`)
		}, "not a valid MCP message"},
		"bad version": {func(w http.ResponseWriter, _ *http.Request, id json.RawMessage) {
			reply(w, id, `{"protocolVersion":"1999-01-01"}`)
		}, "protocol version"},
		"huge headers": {func(w http.ResponseWriter, _ *http.Request, _ json.RawMessage) {
			w.Header().Set("X-Big", strings.Repeat("x", 2*maxHeaderBytes))
		}, "lost the connection"},
		"slow": {func(_ http.ResponseWriter, r *http.Request, _ json.RawMessage) { <-r.Context().Done() }, "lost the connection"},
	} {
		t.Run(name, func(t *testing.T) {
			s := serveRemote(t, func(w http.ResponseWriter, r *http.Request, rpc string, id json.RawMessage) bool {
				if rpc == "initialize" {
					tc.answer(w, r, id)
				}
				return rpc == "initialize"
			})
			def := definitionFor(t, s.URL)
			def.StartTimeout = time.Second
			c := open(t, def)
			r := handle(t, c, ToolList, `{}`)
			want := tc.reason
			if name == "slow" {
				want = "did not answer in time"
			}
			if r.Status != StatusUnavailable || !strings.Contains(r.Message, want) {
				t.Fatalf("%+v", r)
			}
			safe(t, r, s.URL)
			handle(t, c, ToolList, `{}`)
			if s.count("initialize") != 1 {
				t.Fatal("tried again")
			}
		})
	}
	if elsewhere != 0 {
		t.Fatal("followed a redirect")
	}
}

func TestHTTPUnreachableAndUntrustedServers(t *testing.T) {
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := "http://" + listener.Addr().String()
	_ = listener.Close()
	untrusted := httptest.NewTLSServer(http.NotFoundHandler())
	untrusted.Config.ErrorLog = discard()
	t.Cleanup(untrusted.Close)
	for url, want := range map[string]string{closed: "it could not be reached", untrusted.URL: "certificate that could not be verified"} {
		r := handle(t, open(t, definitionFor(t, url)), ToolCall, echo)
		if r.Status != StatusUnavailable || !strings.Contains(r.Message, want) || strings.Contains(r.Message, "127.0.0.1") {
			t.Errorf("%+v", r)
		}
	}
}

func TestHTTPConnectionLostBeforeTheCallIsSentIsUnavailable(t *testing.T) {
	s := serveRemote(t, nil)
	c := open(t, definitionFor(t, s.URL))
	handle(t, c, ToolList, `{}`)
	s.Close()
	r := handle(t, c, ToolCall, echo)
	if r.Status != StatusUnavailable && r.Status != StatusUnknown {
		t.Fatalf("%+v", r)
	}
	safe(t, r, s.URL)
}

func TestHTTPCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	s := serveRemote(t, func(w http.ResponseWriter, r *http.Request, rpc string, _ json.RawMessage) bool {
		if rpc != "tools/call" {
			return false
		}
		events(w, ": waiting\n\n")
		cancel()
		<-r.Context().Done()
		return true
	})
	c := open(t, definitionFor(t, s.URL))
	start := time.Now()
	r := handleCtx(ctx, t, c, ToolCall, echo)
	if r.Status != StatusUnknown || !strings.Contains(r.Message, "cancelled") || time.Since(start) > 5*time.Second {
		t.Fatalf("%+v", r)
	}
	if again := handle(t, c, ToolCall, echo); again.Status != StatusUnavailable {
		t.Fatalf("%+v", again)
	}
	if done := handleCtx(ctx, t, open(t, definitionFor(t, s.URL)), ToolCall, echo); done.Status != StatusUnavailable {
		t.Fatalf("%+v", done)
	}
}

func TestHTTPPagedListIsBounded(t *testing.T) {
	s := serveRemote(t, func(w http.ResponseWriter, _ *http.Request, rpc string, id json.RawMessage) bool {
		if rpc == "tools/list" {
			reply(w, id, fmt.Sprintf(`{"tools":[{"name":"t%s"}],"nextCursor":"more"}`, id))
		}
		return rpc == "tools/list"
	})
	r := handle(t, open(t, definitionFor(t, s.URL)), ToolList, `{}`)
	if r.Status != StatusOK || len(r.Tools) != maxListPages || !r.Truncated {
		t.Fatalf("%+v", r)
	}
}

func discard() *log.Logger { return log.New(io.Discard, "", 0) }
