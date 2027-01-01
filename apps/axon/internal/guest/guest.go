// Package guest runs Axon's workspace tools in a machine other than the one
// that holds the session. Serve is the guest side, `axon guest`: it runs
// read, write, edit, and bash in its own working directory for whoever owns
// its stdin and stdout. Client is the host side: it starts the client's
// bridge command, speaks the same protocol over its stdio, and offers the
// guest's tools to the agent. See docs/designs/rpc.md#guest-workspace.
package guest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"sync"
	"unicode/utf8"

	"github.com/cheetahbyte/axon/internal/attach"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tools"
	_ "github.com/cheetahbyte/axon/internal/tools/bash"  // register the bash tool
	_ "github.com/cheetahbyte/axon/internal/tools/edit"  // register the edit tool
	_ "github.com/cheetahbyte/axon/internal/tools/files" // register the file tools
)

// Version is the protocol version both sides send in hello.
const Version = 1

// Names are the tools a guest runs, sorted.
var Names = []string{"bash", "edit", "read", "write"}

const (
	// maxRequest bounds one line the guest reads; a write's content can be
	// large.
	maxRequest = 64 << 20
	// maxText bounds the text of one result the guest returns.
	maxText = 1 << 20
	// maxImage bounds the decoded image bytes of one result.
	maxImage = 3 << 20
	// maxResponse bounds one line the host reads: maxText escaped as JSON
	// takes at most six bytes per byte, maxImage in base64 four per three,
	// plus the frame around them.
	maxResponse = 6*maxText + maxImage/3*4 + 64<<10
	// maxQueue bounds the bytes waiting to be written to a stalled peer.
	maxQueue = maxRequest
	// truncated ends a result cut to maxText.
	truncated = "\n[Result truncated to 1 MiB by the guest.]"
)

type frame struct {
	ID     int64           `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *Error          `json:"error,omitempty"`
}

// Error is a protocol error; a tool failure is a result with is_error.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// helloParams.Images asks for image blocks; a guest that sends them says so
// in helloResult.Images. An older peer ignores or omits the field and keeps
// to text.
type helloParams struct {
	Version int  `json:"version"`
	Images  bool `json:"images,omitempty"`
}

type helloResult struct {
	Version int      `json:"version"`
	Tools   []string `json:"tools"`
	Images  bool     `json:"images,omitempty"`
}

type callParams struct {
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
}

type cancelParams struct {
	ID int64 `json:"id"`
}

// block is a text block, or an image block of mime and base64 data.
type block struct {
	Type string `json:"type"`
	Text string `json:"text"`
	MIME string `json:"mime"`
	Data string `json:"data"`
}

func (b block) MarshalJSON() ([]byte, error) {
	if b.Type == "image" {
		return json.Marshal(struct {
			Type string `json:"type"`
			MIME string `json:"mime"`
			Data string `json:"data"`
		}{b.Type, b.MIME, b.Data})
	}
	return json.Marshal(struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}{b.Type, b.Text})
}

type callResult struct {
	Content []block `json:"content"`
	IsError bool    `json:"is_error,omitempty"`
}

// readFrame reads one line of at most limit bytes.
func readFrame(r *bufio.Reader, limit int) ([]byte, error) {
	var line []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if len(line)+len(chunk) > limit {
			return nil, fmt.Errorf("a line exceeds %d bytes", limit)
		}
		line = append(line, chunk...)
		switch {
		case err == nil:
			return bytes.TrimRight(line, "\r\n"), nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF) && len(line) > 0:
			return nil, io.ErrUnexpectedEOF
		default:
			return nil, err
		}
	}
}

// outbox writes frames in order from its own goroutine, so that a peer that
// stops reading blocks no sender. A failed write, or more than maxQueue bytes
// waiting behind a stalled peer, calls failed once and drops every later
// frame: what was queued may or may not have arrived.
type outbox struct {
	failed func(error)
	wake   chan struct{}
	quit   chan struct{}
	done   chan struct{} // closed when the goroutine returned

	mu     sync.Mutex
	queue  [][]byte
	queued int
	err    error
}

func newOutbox(w io.Writer, failed func(error)) *outbox {
	o := &outbox{failed: failed, wake: make(chan struct{}, 1), quit: make(chan struct{}), done: make(chan struct{})}
	go o.run(w)
	return o
}

func (o *outbox) send(f frame) {
	data, err := json.Marshal(f)
	if err != nil {
		return
	}
	o.mu.Lock()
	if o.err == nil && o.queued+len(data)+1 > maxQueue {
		o.mu.Unlock()
		o.fail(fmt.Errorf("more than %d bytes wait to be written", maxQueue))
		return
	}
	if o.err == nil {
		o.queue = append(o.queue, append(data, '\n'))
		o.queued += len(data) + 1
	}
	o.mu.Unlock()
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

// fail records the first failure, drops the queue, and calls failed once.
func (o *outbox) fail(err error) {
	o.mu.Lock()
	first := o.err == nil
	if first {
		o.err, o.queue, o.queued = err, nil, 0
	}
	o.mu.Unlock()
	if first {
		o.failed(err)
	}
}

func (o *outbox) error() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.err
}

// close makes the goroutine write what is queued and return.
func (o *outbox) close() { close(o.quit) }

func (o *outbox) run(w io.Writer) {
	defer close(o.done)
	for {
		var quit bool
		select {
		case <-o.wake:
		case <-o.quit:
			quit = true
		}
		o.mu.Lock()
		q, failed := o.queue, o.err != nil
		o.queue, o.queued = nil, 0
		o.mu.Unlock()
		if failed {
			return
		}
		for _, b := range q {
			if _, err := w.Write(b); err != nil {
				o.fail(err)
				return
			}
		}
		if quit {
			return
		}
	}
}

// Serve answers the protocol on in and out until in ends or ctx is done,
// running calls in cwd, and closes both before it returns. Calls run
// concurrently; when Serve returns, every call it started has been
// cancelled and has returned. After the end of input it writes the last
// answers before it returns, unless ctx ends first.
func Serve(ctx context.Context, in io.ReadCloser, out io.WriteCloser, cwd string) error { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	parent := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	box := newOutbox(out, func(error) { cancel() })
	env := core.ToolEnv{Cwd: cwd}
	var (
		mu      sync.Mutex
		running = map[int64]context.CancelFunc{}
		wg      sync.WaitGroup
	)
	reply := func(id int64, result any, e *Error) {
		f := frame{ID: id, Error: e}
		if e == nil {
			f.Result, _ = json.Marshal(result)
		}
		box.send(f)
	}

	// The input is read on its own goroutine so that ctx ends Serve while
	// the input stays open; closing in ends that goroutine.
	lines := make(chan []byte)
	readErr := make(chan error, 1)
	go func() {
		r := bufio.NewReaderSize(in, 64<<10)
		for {
			line, err := readFrame(r, maxRequest)
			if err != nil {
				readErr <- err
				return
			}
			select {
			case lines <- line:
			case <-ctx.Done():
				return
			}
		}
	}()

	var err error
	greeted, images := false, false
loop:
	for {
		var line []byte
		select {
		case <-ctx.Done():
			err = ctx.Err()
			break loop
		case e := <-readErr:
			if !errors.Is(e, io.EOF) {
				err = e
			}
			break loop
		case line = <-lines:
		}
		var f frame
		if json.Unmarshal(line, &f) != nil {
			reply(0, nil, &Error{"invalid_frame", "Expected one JSON object per line."})
			continue
		}
		if f.Method == "cancel" {
			var p cancelParams
			_ = json.Unmarshal(f.Params, &p)
			mu.Lock()
			if stop := running[p.ID]; stop != nil {
				stop()
			}
			mu.Unlock()
			continue
		}
		if f.ID <= 0 {
			reply(0, nil, &Error{"invalid_frame", "A request needs a positive id."})
			continue
		}
		if !greeted {
			var p helloParams
			switch {
			case f.Method != "hello" || json.Unmarshal(f.Params, &p) != nil:
				reply(f.ID, nil, &Error{"handshake_required", "The first request must be hello with a protocol version."})
			case p.Version != Version:
				reply(f.ID, nil, &Error{"unsupported_version", fmt.Sprintf("Use protocol version %d.", Version)})
			default:
				greeted, images = true, p.Images
				reply(f.ID, helloResult{Version, Names, images}, nil)
			}
			continue
		}
		var p callParams
		if f.Method != "call" || json.Unmarshal(f.Params, &p) != nil {
			reply(f.ID, nil, &Error{"invalid_request", "Expected call with tool and arguments."})
			continue
		}
		t, ok := tools.Get(p.Tool)
		if !ok || !slices.Contains(Names, p.Tool) {
			reply(f.ID, nil, &Error{"unsupported_tool", fmt.Sprintf("This guest runs %v, not %q.", Names, p.Tool)})
			continue
		}
		callCtx, stop := context.WithCancel(ctx)
		mu.Lock()
		if running[f.ID] != nil {
			mu.Unlock()
			stop()
			reply(f.ID, nil, &Error{"duplicate_id", "A call with this id is still running."})
			continue
		}
		running[f.ID] = stop
		mu.Unlock()
		wg.Add(1)
		// Only read stores images; without a store it refuses them, as
		// toward a host that did not ask for images.
		callEnv, store := env, (*imageStore)(nil)
		if images && p.Tool == "read" {
			store = &imageStore{data: map[string][]byte{}, mime: map[string]string{}}
			callEnv.Blobs = store
		}
		go func(id int64, args json.RawMessage) {
			defer wg.Done()
			res := run(callCtx, t, callEnv, args)
			mu.Lock()
			delete(running, id)
			mu.Unlock()
			stop()
			reply(id, encode(res, store), nil)
		}(f.ID, p.Arguments)
	}

	cancel()
	wg.Wait()
	box.close()
	if box.error() == nil {
		// A failed outbox may still wait on a stalled write; closing out ends it.
		select {
		case <-box.done:
		case <-parent.Done():
		}
	}
	_ = in.Close()
	_ = out.Close()
	if werr := box.error(); werr != nil && parent.Err() == nil {
		return werr
	}
	return err
}

// run runs one call; a panic in the tool becomes an error result.
func run(ctx context.Context, t core.Tool, env core.ToolEnv, args json.RawMessage) (res core.ToolResult) {
	defer func() {
		if p := recover(); p != nil {
			res = core.ErrorResult(fmt.Sprintf("The tool failed in the guest: %v. Its outcome is unknown.", p))
		}
	}()
	return t.Run(ctx, env, args)
}

// encode keeps text blocks, at most maxText bytes in all, and the image
// blocks whose bytes store holds. Without a store the tools make no images.
func encode(r core.ToolResult, store *imageStore) callResult {
	out := callResult{Content: []block{}, IsError: r.IsError}
	room := maxText
	for _, b := range r.Blocks {
		if b.Type == core.BlockImage && store != nil {
			if data, ok := store.data[b.Blob]; ok {
				out.Content = append(out.Content, block{Type: "image", MIME: store.mime[b.Blob], Data: base64.StdEncoding.EncodeToString(data)})
			}
			continue
		}
		if b.Type != core.BlockText {
			continue
		}
		if len(b.Text) > room {
			cut := room
			for cut > 0 && !utf8.RuneStart(b.Text[cut]) {
				cut--
			}
			out.Content = append(out.Content, block{Type: "text", Text: b.Text[:cut] + truncated})
			return out
		}
		room -= len(b.Text)
		out.Content = append(out.Content, block{Type: "text", Text: b.Text})
	}
	return out
}

// imageStore holds the images of one read call, at most maxImage bytes in
// all, until encode sends them inline: the guest keeps no blobs. It sniffs
// each image, as the host does, so a file named for a format it does not
// hold fails the read instead of the host's check, and sends the sniffed
// MIME type.
type imageStore struct {
	data map[string][]byte
	mime map[string]string
	size int
}

func (s *imageStore) Put(data []byte, _ string) (string, error) {
	mime, ext, ok := attach.Sniff(data)
	if !ok {
		return "", errors.New("the file is not a PNG, JPEG, GIF, or WebP image")
	}
	if s.size+len(data) > maxImage {
		return "", fmt.Errorf("the guest sends at most %d MiB of images per result", maxImage>>20)
	}
	s.size += len(data)
	name := strconv.Itoa(len(s.data)) + ext
	s.data[name] = data
	s.mime[name] = mime
	return name, nil
}

func (s *imageStore) Create(string) (string, io.WriteCloser, error) {
	return "", nil, errors.New("the guest keeps no blobs")
}

func (s *imageStore) Get(name string) ([]byte, error) {
	if data, ok := s.data[name]; ok {
		return data, nil
	}
	return nil, os.ErrNotExist
}

func (s *imageStore) Path(string) string { return "" }
