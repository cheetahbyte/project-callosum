package guest

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/cheetahbyte/axon/internal/attach"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
	"github.com/cheetahbyte/axon/internal/tools"
)

// Client reaches a guest through the client's bridge command, which it
// starts on first use and again on the first call after the guest went
// away. A call never runs on this machine: without a guest it fails, and a
// call cut off by a disconnect fails with an unknown outcome, unretried.
type Client struct {
	argv []string
	dial chan struct{} // held while connecting; a waiter can give up

	mu     sync.Mutex
	conn   *conn // connected, or still waiting for hello
	closed bool
}

// New returns a client that starts argv, without a shell, when a call needs
// the guest.
func New(argv []string) *Client {
	return &Client{argv: slices.Clone(argv), dial: make(chan struct{}, 1)}
}

type response struct {
	result json.RawMessage
	err    *Error
}

type conn struct {
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  io.ReadCloser
	box  *outbox
	done chan struct{} // closed once the reader stopped and the process was reaped

	images bool // the guest sends image blocks; set by hello

	mu      sync.Mutex
	next    int64
	waiters map[int64]chan response
	lost    bool

	pmu    sync.Mutex // held while signalling or reaping the process
	reaped bool
}

var errLost = &Error{"disconnected", "The guest disconnected."}

func (c *Client) get(ctx context.Context) (*conn, error) {
	select {
	case c.dial <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-c.dial }()
	c.mu.Lock()
	closed, cn := c.closed, c.conn
	c.mu.Unlock()
	switch {
	case closed:
		return nil, errors.New("the session is closing")
	case cn != nil && !cn.isLost():
		return cn, nil
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case len(c.argv) == 0:
		return nil, errors.New("no guest command")
	}
	cn, err := start(c.argv)
	if err != nil {
		return nil, err
	}
	// Close stops a guest that is still connecting.
	c.mu.Lock()
	closed = c.closed
	if !closed {
		c.conn = cn
	}
	c.mu.Unlock()
	if closed {
		cn.stop()
		return nil, errors.New("the session is closing")
	}
	raw, e := cn.request(ctx, "hello", helloParams{Version, true})
	var hello helloResult
	if e == nil && (json.Unmarshal(raw, &hello) != nil || hello.Version != Version) {
		e = &Error{"unsupported_version", "The guest answered hello with another protocol version."}
	}
	if e == nil {
		// Set before any call is sent; calls read it after get returns.
		cn.images = hello.Images
		return cn, nil
	}
	cn.stop()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return nil, e
}

func start(argv []string) (*conn, error) {
	cmd := exec.Command(argv[0], argv[1:]...) // #nosec G204 -- command is user-supplied; running it is the tool's purpose
	// Its own process group, so that stop reaches whatever the bridge starts.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	cn := &conn{cmd: cmd, in: in, out: out, done: make(chan struct{}), waiters: map[int64]chan response{}}
	// A failed write may have reached the guest; drop the connection so that
	// its calls end with an unknown outcome.
	cn.box = newOutbox(in, func(error) { cn.drop() })
	go cn.read(bufio.NewReaderSize(out, 64<<10))
	return cn, nil
}

// read delivers responses until the guest's output ends, breaks the
// protocol, or exceeds maxResponse, then fails every waiting call and reaps
// the process.
func (cn *conn) read(r *bufio.Reader) {
	defer close(cn.done)
	for {
		line, err := readFrame(r, maxResponse)
		if err != nil {
			break
		}
		var f frame
		if json.Unmarshal(line, &f) != nil || f.ID <= 0 {
			break
		}
		cn.mu.Lock()
		ch := cn.waiters[f.ID]
		delete(cn.waiters, f.ID)
		cn.mu.Unlock()
		if ch != nil {
			ch <- response{f.Result, f.Error}
		}
	}
	cn.mu.Lock()
	cn.lost = true
	for id, ch := range cn.waiters {
		delete(cn.waiters, id)
		ch <- response{err: errLost}
	}
	cn.mu.Unlock()
	_ = cn.in.Close()
	_ = cn.out.Close()
	cn.box.close()
	cn.pmu.Lock()
	defer cn.pmu.Unlock()
	_ = syscall.Kill(-cn.cmd.Process.Pid, syscall.SIGKILL)
	_ = cn.cmd.Wait()
	cn.reaped = true
}

func (cn *conn) isLost() bool {
	cn.mu.Lock()
	defer cn.mu.Unlock()
	return cn.lost
}

// drop ends the connection without waiting: closing both pipes unblocks a
// stalled write and the reader even when a process outside the bridge's
// group holds them, and the kill skips a reaped group, so that a reused
// process group ID is never signalled.
func (cn *conn) drop() {
	_ = cn.in.Close()
	_ = cn.out.Close()
	cn.pmu.Lock()
	defer cn.pmu.Unlock()
	if !cn.reaped {
		_ = syscall.Kill(-cn.cmd.Process.Pid, syscall.SIGKILL)
	}
}

// stop drops the connection and waits until the bridge was reaped.
func (cn *conn) stop() {
	cn.drop()
	<-cn.done
}

// send queues a request and returns where its response arrives. It never
// blocks on the guest.
func (cn *conn) send(method string, params any) (int64, chan response) {
	ch := make(chan response, 1)
	cn.mu.Lock()
	if cn.lost {
		cn.mu.Unlock()
		ch <- response{err: errLost}
		return 0, ch
	}
	cn.next++
	id := cn.next
	cn.waiters[id] = ch
	cn.mu.Unlock()
	raw, _ := json.Marshal(params)
	cn.box.send(frame{ID: id, Method: method, Params: raw})
	return id, ch
}

func (cn *conn) request(ctx context.Context, method string, params any) (json.RawMessage, *Error) {
	_, ch := cn.send(method, params)
	select {
	case r := <-ch:
		return r.result, r.err
	case <-ctx.Done():
		return nil, &Error{"aborted", ctx.Err().Error()}
	}
}

// Call runs one tool call in the guest and stores the images it returns in
// blobs.
func (c *Client) Call(ctx context.Context, blobs core.BlobStore, name string, args json.RawMessage) core.ToolResult {
	cn, err := c.get(ctx)
	if ctx.Err() != nil {
		return core.ErrorResult(session.AbortedText)
	}
	if err != nil {
		return core.ErrorResult(fmt.Sprintf("Workspace unavailable: %v. Nothing ran.", err))
	}
	id, ch := cn.send("call", callParams{name, args})
	var r response
	select {
	case r = <-ch:
	case <-ctx.Done():
		cn.mu.Lock()
		delete(cn.waiters, id)
		cn.mu.Unlock()
		raw, _ := json.Marshal(cancelParams{id})
		cn.box.send(frame{Method: "cancel", Params: raw})
		return core.ErrorResult(session.AbortedText)
	}
	switch {
	case r.err == errLost:
		return core.ErrorResult("Workspace disconnected during the call: its outcome is unknown, and it was not retried.")
	case r.err != nil:
		return core.ErrorResult(fmt.Sprintf("Workspace refused the call: %s.", r.err.Message))
	}
	return decode(r.result, cn.images, blobs)
}

// decode checks a call result and stores its images in blobs. Every image
// is checked before the first is stored; nothing names a host path.
func decode(raw json.RawMessage, images bool, blobs core.BlobStore) core.ToolResult {
	var res callResult
	if json.Unmarshal(raw, &res) != nil {
		return core.ErrorResult("Workspace returned an invalid result: its outcome is unknown.")
	}
	out := core.ToolResult{IsError: res.IsError}
	type pending struct {
		at        int
		data      []byte
		mime, ext string
	}
	var imgs []pending
	size, imageSize := 0, 0
	for _, b := range res.Content {
		switch {
		case b.Type == "text":
			// A guest cuts its text to maxText and adds the truncation note.
			if size += len(b.Text); size > maxText+len(truncated) {
				return core.ErrorResult("Workspace returned more than 1 MiB of text: its outcome is unknown.")
			}
			out.Blocks = append(out.Blocks, core.Block{Type: core.BlockText, Text: b.Text})
		case b.Type == "image" && images:
			data, err := base64.StdEncoding.Strict().DecodeString(b.Data)
			mime, ext, ok := attach.Sniff(data)
			if err != nil || strings.ContainsAny(b.Data, "\r\n") || !ok || mime != b.MIME {
				return core.ErrorResult("Workspace returned an invalid image: its outcome is unknown.")
			}
			if imageSize += len(data); imageSize > maxImage {
				return core.ErrorResult(fmt.Sprintf("Workspace returned more than %d MiB of images: its outcome is unknown.", maxImage>>20))
			}
			imgs = append(imgs, pending{len(out.Blocks), data, mime, ext})
			out.Blocks = append(out.Blocks, core.Block{Type: core.BlockImage, MIME: mime})
		default:
			return core.ErrorResult("Workspace returned content other than text and images: its outcome is unknown.")
		}
	}
	if len(imgs) > 0 && blobs == nil {
		return core.ErrorResult("Workspace returned an image, but there is no blob store to keep it: its outcome is unknown.")
	}
	for _, i := range imgs {
		name, err := blobs.Put(i.data, i.ext)
		if err != nil {
			return core.ErrorResult(fmt.Sprintf("Cannot store the workspace's image: %v. The call's outcome is unknown.", err))
		}
		out.Blocks[i.at].Blob = name
	}
	return out
}

// Close stops the guest, if it runs, and waits for it. Later calls fail.
func (c *Client) Close() {
	c.mu.Lock()
	c.closed = true
	cn := c.conn
	c.conn = nil
	c.mu.Unlock()
	if cn != nil {
		cn.stop()
	}
}

// Tool returns the guest tool name, or false when the guest runs no such
// tool. Its spec is the local tool's; it never runs locally.
func (c *Client) Tool(name string) (core.Tool, bool) {
	t, ok := tools.Get(name)
	if !ok || !slices.Contains(Names, name) {
		return nil, false
	}
	p := proxy{c, t.Spec()}
	if name == "read" {
		return p, true
	}
	return writing{p}, true
}

type proxy struct {
	c    *Client
	spec core.ToolSpec
}

func (p proxy) Spec() core.ToolSpec { return p.spec }

func (p proxy) Run(ctx context.Context, env core.ToolEnv, args json.RawMessage) core.ToolResult {
	return p.c.Call(ctx, env.Blobs, p.spec.Name, args)
}

// writing is a guest tool that changes the workspace: read-only mode refuses
// it, bash included, since the host can't observe what a command changed.
// Calls to one path, as spelled, run in order; the host resolves nothing.
type writing struct{ proxy }

func (w writing) WritesFile(_ core.ToolEnv, raw json.RawMessage) string {
	var a struct {
		Path string `json:"path"`
	}
	if w.spec.Name == "bash" || json.Unmarshal(raw, &a) != nil || a.Path == "" {
		return ""
	}
	return "guest:" + path.Clean(a.Path)
}
