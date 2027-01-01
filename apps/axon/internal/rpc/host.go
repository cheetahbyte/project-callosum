package rpc

import (
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
)

// hostPrompt is the client's system prompt for a host session: its own text,
// then the text of each named section in declared order. The dispatcher
// replaces section text only while no operation runs, so a run's requests
// all see the same prompt.
type hostPrompt struct {
	System   string        `json:"system"`
	Sections []hostSection `json:"sections,omitempty"`

	text atomic.Pointer[string]
}

type hostSection struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

func (h *hostPrompt) init() error {
	if len(h.System) > maxText {
		return errors.New("host.system may not exceed 1 MiB")
	}
	seen := make(map[string]bool, len(h.Sections))
	for _, s := range h.Sections {
		if strings.TrimSpace(s.Name) == "" || seen[s.Name] {
			return errors.New("host.sections need distinct nonblank names")
		}
		if len(s.Text) > maxText {
			return errors.New("host section text may not exceed 1 MiB")
		}
		seen[s.Name] = true
	}
	h.compose()
	return nil
}

func (h *hostPrompt) compose() {
	parts := []string{}
	if h.System != "" {
		parts = append(parts, h.System)
	}
	for _, s := range h.Sections {
		if s.Text != "" {
			parts = append(parts, s.Text)
		}
	}
	text := strings.Join(parts, "\n\n")
	h.text.Store(&text)
}

func (h *hostPrompt) current() string { return *h.text.Load() }

func (d *driver) setSections(raw json.RawMessage) (interface{}, *protocolError) {
	var p struct {
		Sections []hostSection `json:"sections"`
	}
	if err := params(raw, &p); err != nil {
		return nil, err
	}
	if d.host == nil {
		return nil, invalidParams("Sections require a host session.")
	}
	index := make(map[string]int, len(d.host.Sections))
	for i, s := range d.host.Sections {
		index[s.Name] = i
	}
	seen := make(map[string]bool, len(p.Sections))
	for _, s := range p.Sections {
		if _, ok := index[s.Name]; !ok || seen[s.Name] {
			return nil, invalidParams("Each section must be declared at hello and named once.")
		}
		if len(s.Text) > maxText {
			return nil, invalidParams("Section text may not exceed 1 MiB.")
		}
		seen[s.Name] = true
	}
	if d.active != nil {
		return nil, problem("busy", "An operation is already active.")
	}
	for _, s := range p.Sections {
		d.host.Sections[index[s.Name]].Text = s.Text
	}
	d.host.compose()
	return struct{}{}, nil
}
