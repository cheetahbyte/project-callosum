package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
	somaconfig "github.com/cheetahbyte/soma/pkg/config"
)

type startupConfig struct {
	StorageDir    string `json:"storage_dir"`
	ScriptedModel struct {
		Replies []scriptReply `json:"replies"`
	} `json:"scripted_model,omitempty"`
	Soma *struct {
		Endpoint string `json:"endpoint"`
		Token    string `json:"token"`
	} `json:"soma,omitempty"`
	Models          []string `json:"models,omitempty"`
	DefaultModel    *string  `json:"default_model,omitempty"`
	DefaultThinking *string  `json:"default_thinking,omitempty"`
	// Host opens a host session with the client's prompt; see app.Options.Host.
	Host *hostPrompt `json:"host,omitempty"`
	// Guest names the bridge command that reaches the host session's
	// workspace; see docs/designs/rpc.md#guest-workspace.
	Guest *guestConfig `json:"guest,omitempty"`
}

type guestConfig struct {
	Command []string `json:"command"`
}

type scriptReply struct {
	Blocks []scriptBlock `json:"blocks"`
	Usage  scriptUsage   `json:"usage,omitempty"`
}

type scriptUsage struct {
	Input      int     `json:"input,omitempty"`
	Output     int     `json:"output,omitempty"`
	CacheRead  int     `json:"cache_read,omitempty"`
	CacheWrite int     `json:"cache_write,omitempty"`
	Reasoning  int     `json:"reasoning,omitempty"`
	Cost       float64 `json:"cost,omitempty"`
}

type scriptBlock struct {
	Type   string          `json:"type"`
	Text   *string         `json:"text,omitempty"`
	CallID *string         `json:"call_id,omitempty"`
	Name   *string         `json:"name,omitempty"`
	Args   json.RawMessage `json:"args,omitempty"`
}

func (c startupConfig) apply(ctx context.Context, o *app.Options) error { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	if !filepath.IsAbs(c.StorageDir) {
		return errors.New("config.storage_dir must be an absolute path")
	}
	// The durability barrier stops at storage_dir, so its own entry must
	// already be durable: the host provisions it, and nothing here creates it.
	if info, err := os.Stat(c.StorageDir); err != nil || !info.IsDir() {
		return errors.New("config.storage_dir must be an existing directory")
	}
	o.Isolated = true
	if c.Guest != nil && (c.Host == nil || len(c.Guest.Command) == 0 || strings.TrimSpace(c.Guest.Command[0]) == "") {
		return errors.New("guest requires host and a command")
	}
	if c.Host != nil {
		if err := c.Host.init(); err != nil {
			return err
		}
		o.Host, o.System = true, c.Host.current
	}
	if c.Soma != nil {
		if c.ScriptedModel.Replies != nil || c.DefaultModel == nil || c.DefaultThinking == nil {
			return errors.New("soma requires models, default_model and default_thinking, without scripted_model")
		}
		cfg, err := config.ExplicitSoma(ctx, c.StorageDir, c.Soma.Endpoint, c.Soma.Token, c.Models, *c.DefaultModel, *c.DefaultThinking)
		if err != nil {
			return err
		}
		o.Config = cfg
		return nil
	}
	if c.Models != nil || c.DefaultModel != nil || c.DefaultThinking != nil {
		return errors.New("models and defaults require the soma selector")
	}
	const model = "scripted/offline"
	if o.Model != "" && o.Model != model {
		return fmt.Errorf("scripted sessions require model %s", model)
	}
	replies := c.ScriptedModel.Replies
	if len(replies) == 0 {
		return errors.New("scripted_model requires at least one reply")
	}
	p := &scriptedProvider{}
	seen := map[string]bool{}
	var total core.Usage
	for i, r := range replies {
		u := core.Usage(r.Usage)
		if len(r.Blocks) == 0 || u.Input < 0 || u.Output < 0 || u.CacheRead < 0 || u.CacheWrite < 0 || u.Reasoning < 0 || u.Cost < 0 {
			return fmt.Errorf("reply %d needs blocks and nonnegative usage", i+1)
		}
		total.Add(u)
		// With nonnegative operands, an overflowing int sum always wraps negative.
		if total.Input < 0 || total.Output < 0 || total.CacheRead < 0 || total.CacheWrite < 0 || total.Reasoning < 0 || math.IsInf(total.Cost, 0) || math.IsNaN(total.Cost) {
			return fmt.Errorf("reply %d exceeds cumulative usage limits", i+1)
		}
		m := core.Message{Role: core.RoleAssistant, API: "scripted", StopReason: core.StopEnd, Usage: &u}
		for j, b := range r.Blocks {
			block := core.Block{Type: core.BlockType(b.Type)}
			switch block.Type {
			case core.BlockText, core.BlockThinking:
				if b.Text == nil || b.Name != nil || b.CallID != nil || b.Args != nil {
					return fmt.Errorf("reply %d block %d requires only type and text", i+1, j+1)
				}
				block.Text = *b.Text
			case core.BlockToolCall:
				if b.Text != nil || b.Name == nil || strings.TrimSpace(*b.Name) == "" || b.CallID == nil || strings.TrimSpace(*b.CallID) == "" || seen[*b.CallID] || len(b.Args) == 0 || b.Args[0] != '{' {
					return fmt.Errorf("reply %d block %d requires a unique call_id, name and args object", i+1, j+1)
				}
				seen[*b.CallID] = true
				block.Name, block.CallID, block.Args = *b.Name, *b.CallID, b.Args
				m.StopReason = core.StopToolCalls
			case core.BlockImage:
				return fmt.Errorf("reply %d block %d has unknown type %q", i+1, j+1, b.Type)
			default:
				return fmt.Errorf("reply %d block %d has unknown type %q", i+1, j+1, b.Type)
			}
			m.Blocks = append(m.Blocks, block)
		}
		p.replies = append(p.replies, m)
	}
	subagents := false
	o.Provider, o.Model = p, model
	pc := config.ProviderConfig{Name: "scripted", API: "scripted", Models: []config.ModelInfo{{ID: "offline"}}}
	o.Config = &config.Config{
		Root:     c.StorageDir,
		Config:   &somaconfig.Config{Root: c.StorageDir, Providers: map[string]config.ProviderConfig{pc.Name: pc}},
		Settings: config.Settings{Subagents: &subagents, Search: "builtin"},
	}
	return nil
}

// Only the root agent consumes replies; RPC serializes its operations.
type scriptedProvider struct{ replies []core.Message }

func (p *scriptedProvider) Stream(ctx context.Context, _ core.Request, emit func(core.Delta)) (core.Message, error) {
	if err := ctx.Err(); err != nil {
		return core.Message{}, err
	}
	if len(p.replies) == 0 {
		return core.Message{}, errors.New("scripted model exhausted")
	}
	m := p.replies[0]
	p.replies[0] = core.Message{}
	p.replies = p.replies[1:]
	blocks := m.Blocks
	m.Blocks = nil
	for _, b := range blocks {
		if err := ctx.Err(); err != nil {
			return m, err
		}
		text := b.Text
		if b.Type == core.BlockToolCall {
			text = b.Name
		}
		emit(core.Delta{Kind: core.DeltaKind(b.Type), Text: text})
		m.Blocks = append(m.Blocks, b)
	}
	return m, ctx.Err()
}
