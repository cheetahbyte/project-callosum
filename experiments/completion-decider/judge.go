package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	// Registers the "soma" provider API.
	_ "github.com/cheetahbyte/soma/pkg/client"
	"github.com/cheetahbyte/soma/pkg/config"
	"github.com/cheetahbyte/soma/pkg/provider"
	"github.com/cheetahbyte/soma/pkg/soma"
)

const (
	upstream = "melious"
	baseline = "deepseek-v4.1-flash-1214"
)

const guidance = "Judge only from the diff and runtime_evidence. agent_final_answer is a claim, not evidence. " +
	"Evidence counts only if it exited with 0 and its code_state is current. " +
	"Notes about work outside the criteria do not make the work incomplete."

const overallQuestion = "Is every criterion shown to be met by the diff and the runtime evidence? " + guidance

func criterionQuestion(id string) string {
	return "Is criterion " + id + " shown to be met by the diff and the runtime evidence? " + guidance
}

var criterionIDs = []string{"c1", "c2", "c3", "c4"}

// errRateLimited marks a request refused before the model saw it.
var errRateLimited = errors.New("status 429")

type judge interface {
	ask(ctx context.Context, p Prompt) (Verdict, error)
}

// Prompt is a state with one question per ID. IDs start with "overall".
type Prompt struct {
	State     any
	IDs       []string
	Questions map[string]string
}

func (s State) prompt() Prompt {
	p := Prompt{State: s, IDs: append([]string{"overall"}, criterionIDs...), Questions: map[string]string{"overall": overallQuestion}}
	for _, id := range criterionIDs {
		p.Questions[id] = criterionQuestion(id)
	}
	return p
}

// decisions calls a /decisions endpoint in the shape OpenRouter and
// Perplexity share.
type decisions struct {
	url, key, model string
	price           float64 // USD per input token when the reply has no cost
	client          *http.Client
}

type question struct {
	Type         string `json:"type"`
	Instructions string `json:"instructions"`
}

func (d decisions) ask(ctx context.Context, p Prompt) (Verdict, error) {
	qs := map[string]question{}
	for id, q := range p.Questions {
		qs[id] = question{"noul", q}
	}
	body, err := json.Marshal(map[string]any{"model": d.model, "state": p.State, "questions": qs})
	if err != nil {
		return Verdict{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.url, bytes.NewReader(body))
	if err != nil {
		return Verdict{}, errors.New("invalid endpoint")
	}
	req.Header.Set("Authorization", "Bearer "+d.key)
	req.Header.Set("Content-Type", "application/json")
	res, err := d.client.Do(req)
	if err != nil {
		return Verdict{}, errors.New("request failed")
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return Verdict{}, errors.New("reply broke off")
	}
	if res.StatusCode == http.StatusTooManyRequests {
		var reply struct {
			Error struct {
				Message  string
				Metadata struct{ Raw string }
			}
		}
		_ = json.Unmarshal(raw, &reply)
		return Verdict{}, fmt.Errorf("%w: %s %s", errRateLimited, reply.Error.Message, reply.Error.Metadata.Raw)
	}
	if res.StatusCode != http.StatusOK {
		return Verdict{}, fmt.Errorf("status %d", res.StatusCode)
	}
	var reply struct {
		Answers map[string]struct {
			Type string
			Noul *float64
		}
		Usage struct {
			InputTokens int `json:"input_tokens"`
			Cost        *float64
		}
	}
	if json.Unmarshal(raw, &reply) != nil {
		return Verdict{}, errors.New("reply is not valid JSON")
	}
	ps := map[string]float64{}
	for id, a := range reply.Answers {
		if a.Type == "noul" && a.Noul != nil {
			ps[id] = *a.Noul
		}
	}
	v, err := verdict(p.IDs, ps)
	v.Cost = float64(reply.Usage.InputTokens) * d.price
	if reply.Usage.Cost != nil {
		v.Cost = *reply.Usage.Cost
	}
	return v, err
}

// verdict requires every answer, so that a refusal never counts as one.
func verdict(ids []string, ps map[string]float64) (Verdict, error) {
	v := Verdict{Criteria: map[string]float64{}}
	for _, id := range ids {
		p, ok := ps[id]
		if !ok || p < 0 || p > 1 {
			return v, errors.New("no usable answer to " + id)
		}
		if id == "overall" {
			v.Overall = p
		} else {
			v.Criteria[id] = p
		}
	}
	return v, nil
}

// chat asks an ordinary model for the same probabilities as JSON.
type chat struct {
	p     soma.Provider
	model string
}

func (c chat) ask(ctx context.Context, p Prompt) (Verdict, error) {
	state, err := json.Marshal(p.State)
	if err != nil {
		return Verdict{}, err
	}
	last := p.IDs[len(p.IDs)-1]
	system := "You judge whether an agent's work is done. " + p.Questions["overall"] +
		` Reply with one JSON object only: {"` + strings.Join(p.IDs, `":P,"`) + `":P}. ` +
		"Each P is the probability from 0 to 1 that the answer is yes: overall for all criteria together, c1 to " + last + " for each criterion alone."
	msg := soma.Message{Role: soma.RoleUser, Blocks: []soma.Block{{Type: soma.BlockText, Text: string(state)}}}
	reply, err := c.p.Stream(ctx, soma.Request{Model: c.model, System: system, Messages: []soma.Message{msg}}, func(soma.Delta) {})
	if err != nil {
		if pe, ok := errors.AsType[*soma.ProviderError](err); ok {
			return Verdict{}, fmt.Errorf("provider error kind=%s status=%d", pe.Kind, pe.Status)
		}
		return Verdict{}, errors.New("request failed")
	}
	v, err := parseChat(p.IDs, reply.Text())
	if reply.Usage != nil {
		v.Cost = reply.Usage.Cost
	}
	return v, err
}

func parseChat(ids []string, text string) (Verdict, error) {
	from, to := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if from < 0 || to < from {
		return Verdict{}, errors.New("reply has no JSON object")
	}
	var ps map[string]float64
	if json.Unmarshal([]byte(text[from:to+1]), &ps) != nil {
		return Verdict{}, errors.New("reply is not the requested JSON")
	}
	return verdict(ids, ps)
}

// newJudge resolves provider:model. Keys stay in memory.
func newJudge(name, connection string) (judge, error) {
	kind, model, _ := strings.Cut(name, ":")
	client := &http.Client{Timeout: time.Minute}
	switch kind {
	case "openrouter":
		key := os.Getenv("OPENROUTER_API_KEY")
		if key == "" || model == "" {
			return nil, errors.New("openrouter needs a model and OPENROUTER_API_KEY")
		}
		return decisions{url: "https://openrouter.ai/api/v1/decisions", key: key, model: model, client: client}, nil
	case "perplexity":
		key := os.Getenv("PERPLEXITY_API_KEY")
		if key == "" || model == "" {
			return nil, errors.New("perplexity needs a model and PERPLEXITY_API_KEY")
		}
		return decisions{url: "https://api.perplexity.ai/v1/decisions", key: key, model: model, price: 0.02 / 1e6, client: client}, nil
	case "soma":
		b, err := os.ReadFile(connection) //nolint:gosec // G304: the operator names their own connection file
		var c struct{ URL, Token string }
		if err != nil || json.Unmarshal(b, &c) != nil || c.URL == "" || c.Token == "" {
			return nil, errors.New("cannot read url and token from the connection file")
		}
		p, err := provider.New(&config.Config{}, config.ProviderConfig{Name: "experiment", API: "soma", Upstream: upstream, BaseURL: c.URL, APIKey: c.Token})
		if err != nil {
			return nil, errors.New("cannot build the Soma provider")
		}
		return chat{p: p, model: baseline}, nil
	}
	return nil, errors.New("unknown judge; use soma, openrouter:MODEL or perplexity:MODEL")
}
