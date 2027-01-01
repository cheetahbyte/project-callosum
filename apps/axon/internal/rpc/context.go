package rpc

import (
	"context"
	"encoding/json"

	"github.com/cheetahbyte/axon/internal/compact"
)

func contextCategories(cats []compact.Category) []ContextCategory {
	if len(cats) == 0 {
		return nil
	}
	out := make([]ContextCategory, len(cats))
	for i, c := range cats {
		out[i] = ContextCategory{Name: c.Name, Tokens: c.Tokens, Note: c.Note, Parts: contextCategories(c.Parts)}
	}
	return out
}

func (d *driver) contextInfo(raw json.RawMessage) (ContextResult, *protocolError) {
	if p := params(raw, &struct{}{}); p != nil {
		return ContextResult{}, p
	}
	res := ContextResult{Window: d.sess.Info.ContextWindow, Categories: []ContextCategory{}}
	if m := d.sess.Context; m != nil {
		res.Categories = contextCategories(m.Breakdown())
		res.Tokens = m.Tokens()
		if u, ok := m.LastUsage(); ok {
			res.LastUsage = &ContextUsage{Input: u.Input, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite}
		}
	}
	return res, nil
}

// Context fetches the current model context breakdown from the host.
func (c *Client) Context(ctx context.Context) (ContextResult, error) {
	_, raw, err := c.call(ctx, "context", nil)
	if err != nil {
		return ContextResult{}, err
	}
	var res ContextResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return ContextResult{}, err
	}
	return res, nil
}
