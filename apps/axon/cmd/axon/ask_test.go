package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

func TestAskJSONCancelledWritesNothing(t *testing.T) {
	var out bytes.Buffer
	if err := writeAskJSON(&out, context.Canceled, askOutput{}); err != nil || out.Len() != 0 {
		t.Fatalf("output %q err %v", out.String(), err)
	}
}

func TestAskJSONRecordFollowsCheck(t *testing.T) {
	data, ok, err := askJSON(nil, askOutput{})
	if err != nil || !ok || !strings.Contains(string(data), `"check":null,"record":null`) {
		t.Fatalf("json %s ok %v err %v", data, ok, err)
	}
}

func TestAskJSONRecordKey(t *testing.T) {
	data, ok, err := askJSON(nil, askOutput{})
	if err != nil || !ok || !strings.Contains(string(data), `"record":null`) {
		t.Fatalf("%s %v %v", data, ok, err)
	}
	data, ok, err = askJSON(nil, askOutput{Record: &core.RunRecord{Advisory: "none"}})
	if err != nil || !ok || !strings.Contains(string(data), `"record":{"check":`) {
		t.Fatalf("%s %v %v", data, ok, err)
	}
	_, ok, err = askJSON(context.Canceled, askOutput{})
	if err != nil || ok {
		t.Fatalf("ok %v err %v", ok, err)
	}
}
