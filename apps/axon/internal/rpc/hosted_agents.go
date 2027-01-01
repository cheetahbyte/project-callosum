package rpc

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/subagent"
)

func (d *driver) agents(raw json.RawMessage) (any, *protocolError) {
	if p := params(raw, &struct{}{}); p != nil {
		return nil, p
	}
	var infos []subagent.Info
	if m := d.sess.Subagents; m != nil {
		infos = m.Snapshot(nil)
	}
	return struct {
		Agents []HostedAgent `json:"agents"`
	}{activeAgentSnapshot(infos, time.Now())}, nil
}

func activeAgentSnapshot(infos []subagent.Info, now time.Time) []HostedAgent {
	// The manager reports a lead's inclusive usage; even completed workers
	// contribute to it, but only live rows are sent across the wire.
	workers := make(map[string]core.Usage)
	for _, in := range infos {
		if in.ParentID != "" {
			u := workers[in.ParentID]
			u.Add(in.Usage)
			workers[in.ParentID] = u
		}
	}
	out := make([]HostedAgent, 0)
	for _, in := range infos {
		if in.State != subagent.StateWorking && in.State != subagent.StateNeedsInput {
			continue
		}
		name := in.Nick
		if name == "" {
			name = in.Name
		}
		u := in.Usage
		u.Sub(workers[in.ID])
		out = append(out, HostedAgent{
			ID: in.ID, ParentID: in.ParentID, Name: agentPreview(name), Model: agentPreview(in.Model),
			Task: agentPreview(in.Description), Activity: agentPreview(in.Activity), State: in.State, CanDelegate: in.CanDelegate,
			AgeMS: max(0, now.Sub(in.Started).Milliseconds()), Tokens: max(0, u.Input+u.Output+u.CacheWrite),
		})
	}
	return out
}

func agentPreview(text string) string {
	const maxBytes = 512
	if len(text) <= maxBytes {
		return text
	}
	n := maxBytes - len("…")
	for !utf8.RuneStart(text[n]) {
		n--
	}
	return text[:n] + "…"
}

type stopAgentParams struct {
	ID string `json:"id"`
}

func (d *driver) stopAgent(raw json.RawMessage) (any, *protocolError) {
	var p stopAgentParams
	if bad := params(raw, &p); bad != nil {
		return nil, bad
	}
	if strings.TrimSpace(p.ID) == "" {
		return nil, invalidParams("An agent ID is required.")
	}
	if d.sess.Subagents == nil || !d.sess.Subagents.Stop(p.ID) {
		return nil, problem("not_found", "No active subagent has that ID.")
	}
	return struct{}{}, nil
}

// Agents returns the host's active subagents, oldest start first.
func (c *Client) Agents(ctx context.Context) ([]HostedAgent, error) {
	_, raw, err := c.call(ctx, "agents", struct{}{})
	if err != nil {
		return nil, err
	}
	var result struct {
		Agents []HostedAgent `json:"agents"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	return result.Agents, nil
}

// StopAgent requests cancellation of an active subagent. It returns
// not_found if the agent has already finished or the ID is unknown.
func (c *Client) StopAgent(ctx context.Context, id string) error {
	_, _, err := c.call(ctx, "stop_agent", stopAgentParams{ID: id})
	return err
}
