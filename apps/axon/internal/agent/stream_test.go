package agent

import (
	"context"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

type noticeProvider struct{}

func (noticeProvider) Stream(_ context.Context, _ core.Request, onDelta func(core.Delta)) (core.Message, error) {
	onDelta(core.Delta{Kind: core.DeltaNotice, Text: "careful"})
	return core.Message{Blocks: []core.Block{{Type: core.BlockText, Text: "ok"}}}, nil
}

func TestStreamMapsNotice(t *testing.T) {
	var events []core.Event
	_, err := Stream(context.Background(), noticeProvider{}, core.Request{}, func(e core.Event) { events = append(events, e) })
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Kind != core.EvNotice || events[0].Text != "careful" {
		t.Fatalf("events = %+v", events)
	}
}
