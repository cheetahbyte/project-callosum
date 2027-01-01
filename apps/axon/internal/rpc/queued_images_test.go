package rpc

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/attach"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
)

func imageBlocks(m core.Message) []core.Block {
	var out []core.Block
	for _, b := range m.Blocks {
		if b.Type == core.BlockImage {
			out = append(out, b)
		}
	}
	return out
}

func TestDriverQueuedImages(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	sp := newStepper(textReply("one"), textReply("two"), textReply("three"))
	p, s := submissionDriver(t, nil, sp)
	p.hello()
	f := &frames{p: p}
	img := fmt.Sprintf(`{"name":"a.png","data":%q}`, pngData(t))

	op := f.result(p.request("prompt", `{"text":"hi"}`))["operation_id"].(string)
	<-sp.started

	// Validation follows prompt: blank text needs an image, and images must decode.
	for _, bad := range []string{
		`"text":" "`,
		`"text":"x","images":[{"name":"x","data":"eA=="}]`,
		`"text":"x","images":[` + strings.Repeat(img+",", attach.MaxCount) + img + `]`,
	} {
		f.code(p.request("steer", fmt.Sprintf(`{"operation_id":%q,%s}`, op, bad)), "invalid_params")
	}
	// A rejected keyed input releases its key.
	f.code(p.request("steer", fmt.Sprintf(`{"operation_id":%q,"images":[{"name":"x","data":"eA=="}],"key":"s"}`, op)), "invalid_params")
	f.code(p.request("follow_up", fmt.Sprintf(`{"operation_id":"op999","images":[%s]}`, img)), "stale_operation")

	follow := p.request("follow_up", fmt.Sprintf(`{"operation_id":%q,"text":"caption","images":[%s],"key":"f"}`, op, img))
	f.result(follow)
	steerParams := fmt.Sprintf(`{"operation_id":%q,"images":[%s],"key":"s"}`, op, img)
	steer := p.request("steer", steerParams)
	f.result(steer)
	if items := f.result(p.request("queued_snapshot", `{}`))["items"].([]interface{}); len(items) != 2 {
		t.Fatalf("queued = %v", items)
	}
	// Queued input keeps display metadata, not a second copy of the bytes.
	for _, q := range s.Agent.QueuedSnapshot() {
		if len(q.DisplayImages) != 1 || q.DisplayImages[0].Name != "a.png" || q.DisplayImages[0].Data != nil {
			t.Fatalf("queued display images = %+v", q.DisplayImages)
		}
	}

	// Steering is delivered before the follow-up, each with its stored image.
	for i, want := range []struct {
		id       int64
		text     string
		followUp bool
	}{{steer, "", false}, {follow, "caption", true}} {
		sp.release <- struct{}{}
		d := f.event("delivered")
		images, _ := d["images"].([]interface{})
		if d["request_id"] != float64(want.id) || d["text"] != want.text || d["follow_up"] != want.followUp || len(images) != 1 {
			t.Fatalf("delivery %d = %v", i, d)
		}
		shown, _ := d["display_images"].([]interface{})
		if want := `[{"height":2,"mime":"image/png","name":"a.png","width":2}]`; jsonString(t, shown) != want {
			t.Fatalf("delivery %d display images = %v", i, shown)
		}
		blob, _ := images[0].(map[string]interface{})["blob"].(string)
		if _, err := s.Log.Blobs().Get(blob); blob == "" || err != nil {
			t.Fatalf("delivery %d blob %q: %v", i, blob, err)
		}
		<-sp.started
	}
	sp.release <- struct{}{}
	if fin := f.typ("operation_finished"); fin["outcome"] != "completed" {
		t.Fatalf("finished = %v", fin)
	}
	// A keyed retry after the operation answers with the committed entry.
	if dup := f.result(p.request("steer", steerParams)); dup["duplicate"] != true || dup["entry_id"] == nil {
		t.Fatalf("duplicate steer = %v", dup)
	}
	p.shutdown()

	req := sp.requests()
	last := req[len(req)-1]
	var users []core.Message
	for _, m := range last {
		if m.Role == core.RoleUser {
			users = append(users, m)
		}
	}
	if len(users) != 3 || len(imageBlocks(users[1])) != 1 || len(users[1].Blocks) != 1 ||
		users[2].Text() != "caption" || len(imageBlocks(users[2])) != 1 {
		t.Fatalf("user messages = %+v", users)
	}
	l, err := session.Open(s.Log.Path())
	if err != nil {
		t.Fatal(err)
	}
	if r, existing, err := l.ReserveSubmission("s"); r != nil || existing == "" || err != nil {
		t.Fatalf("reopened key: %v %q %v", r, existing, err)
	}
}

func jsonString(t *testing.T, v interface{}) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestDriverQueuedImagesTakeAndAbort(t *testing.T) {
	g := gateProvider{make(chan struct{}, 1), make(chan struct{})}
	p, s := submissionDriver(t, nil, g)
	p.hello()
	f := &frames{p: p}
	img := fmt.Sprintf(`{"name":"a.png","data":%q}`, pngData(t))
	meta := `[{"height":2,"mime":"image/png","name":"a.png","width":2}]`

	op := f.result(p.request("prompt", `{"text":"hi"}`))["operation_id"].(string)
	<-g.started

	// An image-only draft stays visible in the snapshot and comes back from
	// take_queued with an empty text and its image metadata.
	steer := p.request("steer", fmt.Sprintf(`{"operation_id":%q,"images":[%s],"key":"t"}`, op, img))
	f.result(steer)
	items := f.result(p.request("queued_snapshot", `{}`))["items"].([]interface{})
	if len(items) != 1 || jsonString(t, items[0]) != `{"images":`+meta+`,"text":""}` {
		t.Fatalf("snapshot = %v", items)
	}
	taken := f.result(p.request("take_queued", fmt.Sprintf(`{"operation_id":%q}`, op)))
	if jsonString(t, taken) != fmt.Sprintf(`{"images":[%s],"request_ids":[%d],"texts":[""]}`, meta, steer) {
		t.Fatalf("taken = %v", taken)
	}
	if items := f.result(p.request("queued_snapshot", `{}`))["items"].([]interface{}); len(items) != 0 {
		t.Fatalf("snapshot after take = %v", items)
	}

	// take_queued released the key: the same key queues afresh.
	again := p.request("steer", fmt.Sprintf(`{"operation_id":%q,"images":[%s],"key":"t"}`, op, img))
	if r := f.result(again); r["duplicate"] != nil {
		t.Fatalf("requeued steer = %v", r)
	}
	follow := p.request("follow_up", fmt.Sprintf(`{"operation_id":%q,"text":"later","images":[%s],"key":"a"}`, op, img))
	f.result(follow)

	// Abort drops both undelivered and releases their keys.
	f.result(p.request("abort", fmt.Sprintf(`{"operation_id":%q}`, op)))
	fin := f.typ("operation_finished")
	if fin["outcome"] != "aborted" || jsonString(t, fin["undelivered_request_ids"]) != fmt.Sprintf("[%d,%d]", again, follow) {
		t.Fatalf("finished = %v", fin)
	}
	p.shutdown()

	l, err := session.Open(s.Log.Path())
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"t", "a"} {
		r, existing, err := l.ReserveSubmission(key)
		if r == nil || existing != "" || err != nil {
			t.Fatalf("key %q after abort: %v %q %v", key, r, existing, err)
		}
		r.Cancel()
	}
}

// TestDriverQueuedImagesEntryAndFull: a queued append_entry keeps its image
// metadata, and a full queue refuses images before decoding them.
func TestDriverQueuedImagesEntryAndFull(t *testing.T) {
	g := gateProvider{make(chan struct{}, 1), make(chan struct{})}
	p, s := submissionDriver(t, nil, g)
	p.hello()
	f := &frames{p: p}
	img := fmt.Sprintf(`{"name":"a.png","data":%q}`, pngData(t))

	op := f.result(p.request("prompt", `{"text":"hi"}`))["operation_id"].(string)
	<-g.started

	f.result(p.request("append_entry", fmt.Sprintf(`{"kind":"bot","images":[%s]}`, img)))
	q := s.Agent.QueuedSnapshot()
	if len(q) != 1 || len(q[0].DisplayImages) != 1 || q[0].DisplayImages[0].Name != "a.png" || q[0].DisplayImages[0].Data != nil {
		t.Fatalf("queued entry = %+v", q)
	}
	for i := 1; i < maxPending; i++ {
		f.result(p.request("steer", fmt.Sprintf(`{"operation_id":%q,"text":"t%d"}`, op, i)))
	}
	// Undecodable images answer queue_full: the capacity check comes first.
	bad := `[{"name":"x","data":"eA=="}]`
	f.code(p.request("steer", fmt.Sprintf(`{"operation_id":%q,"images":%s}`, op, bad)), "queue_full")
	f.code(p.request("append_entry", fmt.Sprintf(`{"kind":"bot","images":%s}`, bad)), "queue_full")
	f.code(p.request("steer", fmt.Sprintf(`{"operation_id":%q,"text":"over"}`, op)), "queue_full")
	f.result(p.request("abort", fmt.Sprintf(`{"operation_id":%q}`, op)))
	f.typ("operation_finished")
	p.shutdown()
}
