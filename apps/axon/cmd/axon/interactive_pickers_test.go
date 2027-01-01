package main

import (
	"reflect"
	"testing"
	"time"
)

func TestModelItemsGroupByProviderCurrentFirst(t *testing.T) {
	refs := []string{"anthropic/a1", "openai/o1", "anthropic/a2", "local/l1", "openai/o2"}
	items := modelItems(refs, "openai/o2", func(ref string) int {
		if ref == "local/l1" {
			return 0
		}
		return 500_000
	})
	var got []string
	for _, it := range items {
		got = append(got, it.Value)
	}
	want := []string{"openai/o1", "openai/o2", "anthropic/a1", "anthropic/a2", "local/l1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	if o := items[1]; !o.Mark || o.Label != "o2" || o.Detail != "openai" || o.Right != "500k" || o.Alias != "openai/o2" {
		t.Errorf("current model item %+v", o)
	}
	if items[0].Mark || items[4].Right != "" {
		t.Errorf("only the current model is marked, an unknown window is not shown: %+v %+v", items[0], items[4])
	}
}

func TestLevelItemsMarkCurrent(t *testing.T) {
	items := levelItems([]string{"low", "medium"}, "medium")
	if items[0].Right != "" || items[1].Right != "current" || items[1].Value != "medium" {
		t.Errorf("%+v", items)
	}
}

func TestResumeItems(t *testing.T) {
	now := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	infos := []resumeSummary{
		{ID: "self", FirstUser: "x", Modified: now},
		{ID: "id1", FirstUser: "fix the **parser** bug", Modified: now.Add(-2 * time.Hour)},
		{ID: "id2", Modified: now.Add(-30 * time.Hour)},
	}
	items := resumeItems(infos, "self", now)
	if len(items) != 2 || items[0].Label != "fix the parser bug" || items[0].Right != "2h ago" || items[0].Value != "id1" || items[0].Detail != "" {
		t.Fatalf("%+v", items)
	}
	if items[1].Label != "(no messages)" || items[1].Detail != "id2" || items[1].Right != "yesterday" {
		t.Errorf("%+v", items[1])
	}
}

func TestRelativeAge(t *testing.T) {
	now := time.Date(2026, 11, 13, 1, 0, 0, 0, time.UTC)
	cases := []struct {
		ago  time.Duration
		want string
	}{
		{10 * time.Second, "just now"},
		{5 * time.Minute, "5m ago"},
		{3 * time.Hour, "3h ago"},
		{25 * time.Hour, "yesterday"},
		{50 * time.Hour, "Nov 10"},
		{-time.Hour, "just now"},
		{24 * 365 * time.Hour, "Nov 13 2025"},
	}
	for _, c := range cases {
		if got := relativeAge(now.Add(-c.ago), now); got != c.want {
			t.Errorf("%v: got %q, want %q", c.ago, got, c.want)
		}
	}
}
