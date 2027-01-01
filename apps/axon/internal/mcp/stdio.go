package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

const stderrKeep = 2048

type stdioConn struct {
	cmd   *exec.Cmd
	roots []string
	stdin io.WriteCloser
	wmu   sync.Mutex

	mu      sync.Mutex
	pending map[int64]chan rpcMsg
	nextID  int64
	tail    []byte

	exited chan struct{} // closed when stdout ends
	waited chan struct{} // closed when the process has been reaped
}

func startStdio(cfg ServerConfig, cwd string) (*stdioConn, error) {
	cmd := exec.Command(cfg.Command, cfg.Args...) // #nosec G204 -- command is user-supplied; running it is the tool's purpose
	cmd.Dir = cwd
	cmd.Env = os.Environ()
	for k, v := range cfg.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	c := &stdioConn{cmd: cmd, roots: cfg.Roots, stdin: stdin, pending: map[int64]chan rpcMsg{}, exited: make(chan struct{}), waited: make(chan struct{})}
	cmd.Stderr = tailWriter{c}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("starting %s: %w", cfg.Command, err)
	}
	go c.read(stdout)
	go func() {
		<-c.exited
		_ = cmd.Wait()
		close(c.waited)
	}()
	return c, nil
}

type tailWriter struct{ c *stdioConn }

func (w tailWriter) Write(p []byte) (int, error) {
	w.c.mu.Lock()
	defer w.c.mu.Unlock()
	w.c.tail = append(w.c.tail, p...)
	if len(w.c.tail) > stderrKeep {
		w.c.tail = w.c.tail[len(w.c.tail)-stderrKeep:]
	}
	return len(p), nil
}

func (c *stdioConn) read(r io.Reader) {
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadBytes('\n')
		if line = bytes.TrimSpace(line); len(line) > 0 {
			c.dispatch(line)
		}
		if err != nil {
			break
		}
	}
	close(c.exited)
}

func (c *stdioConn) dispatch(line []byte) {
	var m rpcMsg
	if json.Unmarshal(line, &m) != nil {
		return
	}
	if m.Method != "" {
		if len(m.ID) > 0 {
			_ = c.write(serverReply(m, c.roots))
		}
		return
	}
	var id int64
	if json.Unmarshal(m.ID, &id) != nil {
		return
	}
	c.mu.Lock()
	ch := c.pending[id]
	delete(c.pending, id)
	c.mu.Unlock()
	if ch != nil {
		ch <- m
	}
}

// serverReply answers a request from the server: ping and roots/list, and nothing else.
func serverReply(m rpcMsg, roots []string) []byte {
	r := rpcMsg{JSONRPC: "2.0", ID: m.ID}
	switch {
	case m.Method == "ping":
		r.Result = json.RawMessage("{}")
	case m.Method == "roots/list" && len(roots) > 0:
		list := make([]map[string]string, len(roots))
		for i, p := range roots {
			list[i] = map[string]string{"uri": (&url.URL{Scheme: "file", Path: p}).String()}
		}
		r.Result, _ = json.Marshal(map[string]any{"roots": list})
	default:
		r.Error = &RPCError{Code: -32601, Message: "method not supported"}
	}
	b, _ := json.Marshal(r)
	return b
}

func (c *stdioConn) write(b []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err := c.stdin.Write(append(b, '\n'))
	return err
}

func (c *stdioConn) exitError() error {
	c.mu.Lock()
	tail := strings.TrimSpace(string(c.tail))
	c.mu.Unlock()
	if tail != "" {
		return fmt.Errorf("the server process exited; its stderr ended with: %s", tail)
	}
	return errors.New("the server process exited")
}

func (c *stdioConn) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	select {
	case <-c.exited:
		return nil, c.exitError()
	default:
	}
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	ch := make(chan rpcMsg, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	forget := func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}
	idRaw, _ := json.Marshal(id)
	body, err := marshalRequest(idRaw, method, params)
	if err != nil {
		forget()
		return nil, err
	}
	if err := c.write(body); err != nil {
		forget()
		return nil, c.exitError()
	}
	select {
	case m := <-ch:
		if m.Error != nil {
			return nil, m.Error
		}
		return m.Result, nil
	case <-c.exited:
		forget()
		return nil, c.exitError()
	case <-ctx.Done():
		forget()
		_ = c.notify(context.Background(), "notifications/cancelled", map[string]any{"requestId": id, "reason": "timeout or cancelled"})
		return nil, ctx.Err()
	}
}

func marshalRequest(id json.RawMessage, method string, params any) ([]byte, error) {
	m := rpcMsg{JSONRPC: "2.0", ID: id, Method: method}
	if params != nil {
		p, err := json.Marshal(params)
		if err != nil {
			return nil, err
		}
		m.Params = p
	}
	return json.Marshal(m)
}

func (c *stdioConn) notify(_ context.Context, method string, params any) error {
	b, err := marshalRequest(nil, method, params)
	if err != nil {
		return err
	}
	return c.write(b)
}

func (c *stdioConn) setVersion(string) {}

func (c *stdioConn) dead() bool {
	select {
	case <-c.exited:
		return true
	default:
		return false
	}
}

// close follows the specification: close stdin and send SIGTERM to the whole
// process group so wrappers such as npx exit promptly, then SIGKILL if needed.
func (c *stdioConn) close() {
	_ = c.stdin.Close()
	pgid := c.cmd.Process.Pid
	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	if !waitFor(c.waited, 5*time.Millisecond) {
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		<-c.waited
	}
}

func waitFor(ch <-chan struct{}, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ch:
		return true
	case <-t.C:
		return false
	}
}
