package runtime_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/config"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// settingsHost is a runtime whose model configuration comes from the
// client's environment defaults and the two settings files, never from the
// test process's own environment.
type settingsHost struct {
	t         *testing.T
	rt        *runtime.Runtime
	workspace string
	dataDir   string
	gateway   *scripted
	catalog   atomic.Int64 // catalog requests received
}

// newSettingsHost starts a gateway that answers every request with "ok"
// and lists models for the catalog, and a runtime whose environment
// defaults reach it. env overrides or adds environment defaults.
func newSettingsHost(t *testing.T, models []config.ModelInfo, env map[string]string) *settingsHost {
	t.Helper()
	h := &settingsHost{t: t}
	h.gateway = &scripted{t: t, step: func(int, wire.Request) string { return answer("ok") }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/info" {
			h.gateway.serve(w, r)
			return
		}
		h.catalog.Add(1)
		w.Header().Set("Soma-Protocol", "2")
		_ = json.NewEncoder(w).Encode(wire.Info{Models: models})
	}))
	t.Cleanup(srv.Close)
	h.gateway.srv = srv
	var err error
	if h.workspace, err = filepath.EvalSymlinks(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	h.dataDir = filepath.Join(t.TempDir(), "data")
	defaults := map[string]string{"SOMA_URL": srv.URL, "SOMA_TOKEN": "secret-token", "SOMA_UPSTREAM": "fixture"}
	for k, v := range env {
		defaults[k] = v
	}
	h.rt = runtime.New(runtime.Options{
		DataDir: h.dataDir, Workspace: h.workspace,
		Environment: func(key string) string { return defaults[key] },
	})
	return h
}

func (h *settingsHost) user(content string) {
	h.t.Helper()
	settingsWrite(h.t, filepath.Join(h.dataDir, "config.toml"), content)
}

func (h *settingsHost) project(content string) {
	h.t.Helper()
	settingsWrite(h.t, filepath.Join(h.workspace, ".callosum", "config.toml"), content)
}

func settingsWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// last returns the most recent model request.
func (h *settingsHost) last() wire.Request {
	h.t.Helper()
	reqs := h.gateway.requests()
	if len(reqs) == 0 {
		h.t.Fatal("no model request was sent")
	}
	return reqs[len(reqs)-1]
}

// settingsOf returns the settings a run reported.
func settingsOf(t *testing.T, seen *events) runtime.Settings {
	t.Helper()
	got := seen.of(runtime.EventSettings)
	if len(got) != 1 {
		t.Fatalf("settings events = %d, want 1", len(got))
	}
	return *got[0].Settings
}

func allEfforts(ids ...string) []config.ModelInfo {
	out := make([]config.ModelInfo, len(ids))
	for i, id := range ids {
		out[i] = config.ModelInfo{ID: id}
	}
	return out
}

// A run with no model in its request takes endpoint, token and upstream
// from the environment defaults and model and effort from the files, a
// project file over the user file, the environment over both and the
// request over everything, for saved and ephemeral runs alike.
func TestSettingsPrecedenceReachesTheProvider(t *testing.T) {
	const userFile = "model = \"user-model\"\neffort = \"low\"\n"
	models := allEfforts("user-model", "project-model", "env-model", "request-model")
	for _, tc := range []struct {
		name                    string
		project                 string
		env                     map[string]string
		choice                  inference.Config
		model, effort           string
		modelSource, effortFrom string
	}{
		{name: "user file", model: "user-model", effort: "low", modelSource: "user", effortFrom: "user"},
		{name: "project over user", project: "model = \"project-model\"\neffort = \"medium\"\n",
			model: "project-model", effort: "medium", modelSource: "project", effortFrom: "project"},
		{name: "project effort only", project: "effort = \"high\"\n", model: "user-model", effort: "high", modelSource: "user", effortFrom: "project"},
		{name: "environment over files", project: "model = \"project-model\"\n", env: map[string]string{"SOMA_MODEL": "env-model", "CALLOSUM_EFFORT": "xhigh"},
			model: "env-model", effort: "xhigh", modelSource: "env", effortFrom: "env"},
		{name: "request over environment", env: map[string]string{"SOMA_MODEL": "env-model"}, choice: inference.Config{Model: "request-model", Effort: "minimal"},
			model: "request-model", effort: "minimal", modelSource: "request", effortFrom: "request"},
		{name: "request hides a configured effort", choice: inference.Config{Effort: "default"},
			model: "user-model", effort: "", modelSource: "user", effortFrom: "request"},
	} {
		for _, ephemeral := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s ephemeral=%t", tc.name, ephemeral), func(t *testing.T) {
				h := newSettingsHost(t, models, tc.env)
				h.user(userFile)
				if tc.project != "" {
					h.project(tc.project)
				}
				var seen events
				res, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "go", Model: tc.choice, Ephemeral: ephemeral}, seen.observe)
				if err != nil || res.Outcome != inference.OutcomeCompleted {
					t.Fatalf("run: %+v, %v", res, err)
				}
				if got := h.last(); got.Model != tc.model || got.Thinking != tc.effort {
					t.Errorf("provider got model %q thinking %q, want %q %q", got.Model, got.Thinking, tc.model, tc.effort)
				}
				s := settingsOf(t, &seen)
				if string(s.Model.Source) != tc.modelSource || string(s.Effort.Source) != tc.effortFrom || s.Endpoint.Source != "env" || !s.TokenSet {
					t.Errorf("settings %+v", s)
				}
				wantCatalog := int64(1)
				if tc.effort == "" {
					wantCatalog = 0 // no effort: nothing to verify
				}
				if got := h.catalog.Load(); got != wantCatalog {
					t.Errorf("catalog requests = %d, want %d", got, wantCatalog)
				}
			})
		}
	}
}

// Settings reports what is in effect with its sources, offline, and never
// the token or an endpoint that embeds a credential, neither in the view
// nor in the settings event of a run.
func TestSettingsViewRedactsCredentials(t *testing.T) {
	credentialURL := (&url.URL{Scheme: "https", Host: "soma.example", User: url.UserPassword("user", "url-sekret")}).String()
	h := newSettingsHost(t, nil, map[string]string{"SOMA_URL": credentialURL, "SOMA_MODEL": "env-model"})
	h.user("upstream = \"user-up\"\neffort = \"high\"\n")
	s, err := h.rt.Settings(inference.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if !s.EndpointRedacted || s.Endpoint.Value != "" || s.Endpoint.Source != "env" || !s.TokenSet {
		t.Errorf("endpoint %+v redacted %t token %t", s.Endpoint, s.EndpointRedacted, s.TokenSet)
	}
	if s.Upstream.Value != "fixture" || s.Upstream.Source != "env" || s.Model.Value != "env-model" || s.Effort.Value != "high" || s.Effort.Source != "user" {
		t.Errorf("settings %+v", s)
	}
	if s.UserFile.Status != "loaded" || s.ProjectFile.Status != "absent" || s.Workspace != h.workspace {
		t.Errorf("files %+v %+v workspace %q", s.UserFile, s.ProjectFile, s.Workspace)
	}
	if shown := fmt.Sprintf("%+v", s); strings.Contains(shown, "sekret") || strings.Contains(shown, "secret-token") {
		t.Errorf("settings show a credential: %s", shown)
	}
	if h.catalog.Load() != 0 || len(h.gateway.requests()) != 0 {
		t.Error("the settings view contacted the gateway")
	}
	if _, statErr := os.Stat(filepath.Join(h.dataDir, "history.db")); statErr == nil {
		t.Error("the settings view opened the history")
	}

	// With nothing configured every value is unset, and that is no error.
	bare := runtime.New(runtime.Options{DataDir: h.dataDir + "-none", Workspace: h.workspace})
	s, err = bare.Settings(inference.Config{})
	if err != nil || s.Endpoint.Value != "" || s.EndpointRedacted || s.Model.Source != "default" || s.Effort.Value != "default" || s.TokenSet {
		t.Errorf("bare settings %+v, %v", s, err)
	}
}

// A project file may suggest a model and an effort and nothing else. A
// file that names where data goes or a credential refuses the view and
// every run before anything is recorded or sent, without showing a value.
func TestInvalidProjectSettingsRefuseTheRun(t *testing.T) {
	for name, file := range map[string]string{
		"endpoint": setting("endpoint", "https://hidden-value.example"),
		"upstream": setting("upstream", "hidden-value"),
		"token":    setting("token", "hidden-value"),
		"unknown":  setting("shell", "hidden-value"),
		"effort":   setting("effort", "hidden-value"),
		"syntax":   "model = hidden-value\n",
	} {
		t.Run(name, func(t *testing.T) {
			h := newSettingsHost(t, nil, map[string]string{"SOMA_MODEL": "env-model"})
			h.project(file)
			_, viewErr := h.rt.Settings(inference.Config{})
			_, durableErr := h.rt.Run(deadline(t), runtime.Request{Prompt: "go"}, nil)
			_, ephemeralErr := h.rt.Run(deadline(t), runtime.Request{Prompt: "go", Ephemeral: true}, nil)
			for what, err := range map[string]error{"view": viewErr, "durable": durableErr, "ephemeral": ephemeralErr} {
				ie, ok := errors.AsType[*inference.InputError](err)
				if !ok || ie.Field != "settings" || !strings.Contains(ie.Message, "config.toml") || strings.Contains(err.Error(), "hidden-value") {
					t.Errorf("%s: err = %v, want a settings input error without the value", what, err)
				}
			}
			if len(h.gateway.requests()) != 0 || h.catalog.Load() != 0 {
				t.Error("the gateway was contacted")
			}
			if list, err := h.rt.Conversations(t.Context()); err != nil || len(list) != 0 {
				t.Errorf("conversations = %v, %v, want none", list, err)
			}
		})
	}
}

// A setting that nothing supplies is named before anything is opened.
func TestMissingSettingsAreNamed(t *testing.T) {
	for _, tc := range []struct{ field, unset, hint string }{
		{"endpoint", "SOMA_URL", "SOMA_URL"},
		{"token", "SOMA_TOKEN", "SOMA_TOKEN"},
		{"upstream", "SOMA_UPSTREAM", "SOMA_UPSTREAM"},
		{"model", "", "SOMA_MODEL"},
	} {
		env := map[string]string{"SOMA_MODEL": "m"}
		if tc.unset == "" {
			env["SOMA_MODEL"] = ""
		} else {
			env[tc.unset] = ""
		}
		h := newSettingsHost(t, nil, env)
		_, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "go"}, nil)
		ie, ok := errors.AsType[*inference.InputError](err)
		if !ok || ie.Field != tc.field || !strings.Contains(ie.Message, tc.hint) || strings.Contains(err.Error(), "secret-token") {
			t.Errorf("%s: err = %v", tc.field, err)
		}
	}
}

// An effort the model does not support is refused, never replaced or
// dropped: nothing is recorded and no inference request is sent.
func TestUnsupportedEffortIsRefusedBeforeAnythingIsSent(t *testing.T) {
	h := newSettingsHost(t, []config.ModelInfo{{ID: "m", Thinking: []string{"off", "low"}}}, map[string]string{"SOMA_MODEL": "m"})
	for _, ephemeral := range []bool{false, true} {
		_, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "go", Model: inference.Config{Effort: "high"}, Ephemeral: ephemeral}, nil)
		refusal := lifeRefusal(t, err, runtime.RefusedEffort)
		if !strings.Contains(refusal.Detail, "off, low") || strings.Contains(err.Error(), "secret-token") {
			t.Errorf("refusal %q", refusal.Detail)
		}
	}
	h.project("effort = \"xhigh\"\n")
	_, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "go"}, nil)
	_ = lifeRefusal(t, err, runtime.RefusedEffort)
	if len(h.gateway.requests()) != 0 {
		t.Errorf("%d inference requests were sent", len(h.gateway.requests()))
	}
	if list, err := h.rt.Conversations(t.Context()); err != nil || len(list) != 0 {
		t.Errorf("conversations = %v, %v, want none", list, err)
	}
	// A supported effort passes the same check.
	if res, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "go", Model: inference.Config{Effort: "low"}}, nil); err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("supported effort: %+v, %v", res, err)
	}
	if got := h.last().Thinking; got != "low" {
		t.Errorf("thinking %q", got)
	}
}

// A saved conversation keeps its model: defaults from the files or the
// environment that change later do not move it, and a handoff naming a
// model starts a new conversation and leaves the source on its own model.
func TestSavedConversationDefaultsAndHandoff(t *testing.T) {
	env := map[string]string{}
	h := newSettingsHost(t, nil, nil)
	h.rt = runtime.New(runtime.Options{DataDir: h.dataDir, Workspace: h.workspace, Environment: func(key string) string {
		if v, ok := env[key]; ok {
			return v
		}
		return map[string]string{"SOMA_URL": h.gateway.srv.URL, "SOMA_TOKEN": "secret-token", "SOMA_UPSTREAM": "fixture"}[key]
	}})
	h.user("model = \"first-model\"\n")
	_, first := lifeComplete(t, h.rt, runtime.Request{Prompt: "start"})

	// The defaults change; the conversation does not.
	h.project("model = \"project-model\"\n")
	env["SOMA_MODEL"] = "env-model"
	var seen events
	res, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "more", Conversation: first.ConversationID}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("continue: %+v, %v", res, err)
	}
	if s := settingsOf(t, &seen); h.last().Model != "first-model" || s.Model.Value != "first-model" || s.Model.Source != "conversation" {
		t.Errorf("continuation used model %q, settings %+v", h.last().Model, s.Model)
	}
	// A new conversation takes the new default.
	if lifeComplete(t, h.rt, runtime.Request{Prompt: "fresh"}); h.last().Model != "env-model" {
		t.Errorf("new conversation used %q", h.last().Model)
	}

	// A handoff without a model stays on the source's model.
	_, same := lifeComplete(t, h.rt, runtime.Request{Prompt: "carry on", HandoffOf: first.ConversationID})
	if h.last().Model != "first-model" || same.SwitchedFrom != "" {
		t.Errorf("plain handoff used %q, switched from %q", h.last().Model, same.SwitchedFrom)
	}
	// A handoff that names a model switches deliberately.
	_, handed := lifeComplete(t, h.rt, runtime.Request{Prompt: "carry on", HandoffOf: first.ConversationID, Model: inference.Config{Model: "other-model"}})
	if h.last().Model != "other-model" || handed.SwitchedFrom != "first-model" || handed.HandoffOf != first.ConversationID || handed.ConversationID == first.ConversationID {
		t.Errorf("handoff used %q, accepted %+v", h.last().Model, handed)
	}
	// Both conversations go on with their own model.
	if lifeComplete(t, h.rt, runtime.Request{Prompt: "next", Conversation: handed.ConversationID}); h.last().Model != "other-model" {
		t.Errorf("new conversation continued on %q", h.last().Model)
	}
	if lifeComplete(t, h.rt, runtime.Request{Prompt: "next", Conversation: first.ConversationID}); h.last().Model != "first-model" {
		t.Errorf("source continued on %q", h.last().Model)
	}
}

func TestSavedTurnSwitchesTargetsAndKeepsContextAndAttribution(t *testing.T) {
	h := newSettingsHost(t, allEfforts("first-model", "second-model"), map[string]string{
		"SOMA_MODEL": "env-model", "SOMA_UPSTREAM": "env-upstream", "CALLOSUM_EFFORT": "default",
	})
	_, first := lifeComplete(t, h.rt, runtime.Request{Prompt: "earlier prompt", Model: inference.Config{
		Model: "first-model", Upstream: "first-upstream",
	}})
	_, modelOnly := lifeComplete(t, h.rt, runtime.Request{Prompt: "change just model", Conversation: first.ConversationID,
		Model: inference.Config{Model: "second-model"}})
	_, upstreamOnly := lifeComplete(t, h.rt, runtime.Request{Prompt: "change upstream and effort", Conversation: first.ConversationID,
		Model: inference.Config{Upstream: "second-upstream", Effort: "low"}})
	_, inherited := lifeComplete(t, h.rt, runtime.Request{Prompt: "inherit switched target", Conversation: first.ConversationID})
	if req := h.last(); req.Model != "second-model" || req.Thinking != "low" {
		t.Errorf("inherited target = %q effort %q", req.Model, req.Thinking)
	}
	_, both := lifeComplete(t, h.rt, runtime.Request{Prompt: "change both", Conversation: first.ConversationID,
		Model: inference.Config{Upstream: "third-upstream", Model: "first-model", Effort: runtime.EffortDefault}})
	var seen events
	result, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "resume latest", Conversation: first.ConversationID}, seen.observe)
	if err != nil || result.Outcome != inference.OutcomeCompleted {
		t.Fatalf("default continuation: %+v, %v", result, err)
	}
	latest := seen.accepted(t)
	for _, tc := range []struct {
		accepted                          runtime.Accepted
		previous, upstream, model, effort string
	}{
		{first, "", "first-upstream", "first-model", ""},
		{modelOnly, first.RunID, "first-upstream", "second-model", ""},
		{upstreamOnly, modelOnly.RunID, "second-upstream", "second-model", "low"},
		{inherited, upstreamOnly.RunID, "second-upstream", "second-model", "low"},
		{both, inherited.RunID, "third-upstream", "first-model", ""},
		{latest, both.RunID, "third-upstream", "first-model", ""},
	} {
		if tc.accepted.ConversationID != first.ConversationID || tc.accepted.HandoffOf != "" || tc.accepted.FollowsRunID != tc.previous {
			t.Errorf("turn accepted as %+v, want conversation %s following %s", tc.accepted, first.ConversationID, tc.previous)
		}
		rec, err := h.rt.RunRecord(t.Context(), tc.accepted.RunID)
		if err != nil || rec.Upstream != tc.upstream || rec.Model != tc.model || rec.Effort != tc.effort {
			t.Errorf("run %s target = %s/%s/%s, %v", tc.accepted.RunID, rec.Upstream, rec.Model, rec.Effort, err)
		}
	}
	if s := settingsOf(t, &seen); s.Upstream.Source != "conversation" || s.Model.Source != "conversation" || s.Effort.Source != "conversation" {
		t.Errorf("default continuation settings: %+v", s)
	}
	if got := h.gateway.requestedUpstreams(); !slices.Equal(got, []string{"first-upstream", "first-upstream", "second-upstream", "second-upstream", "third-upstream", "third-upstream"}) {
		t.Errorf("upstreams sent to Soma: %v", got)
	}
	if req := h.last(); req.Model != "first-model" || len(req.Messages) < 3 || req.Messages[0].Blocks[0].Text != "earlier prompt" ||
		req.Messages[1].Blocks[0].Text != "ok" || lastText(req) != "resume latest" {
		t.Errorf("continued request = %+v", req)
	}
}

func TestSavedTurnReceiptChecksOriginalChoicesBeforeCatalogAndCurrentPin(t *testing.T) {
	h := newSettingsHost(t, allEfforts("first-model", "second-model"), map[string]string{"SOMA_MODEL": "first-model"})
	_, first := lifeComplete(t, h.rt, runtime.Request{Prompt: "first"})
	choice := runtime.Request{Prompt: "switch", Conversation: first.ConversationID, NextTurn: true, ExpectedRunID: first.RunID,
		RequestID: "chosen-target", Model: inference.Config{Upstream: "second-upstream", Model: "second-model", Effort: "low"}}
	_, second := lifeComplete(t, h.rt, choice)
	_, third := lifeComplete(t, h.rt, runtime.Request{Prompt: "again", Conversation: first.ConversationID,
		Model: inference.Config{Upstream: "fixture", Model: "first-model", Effort: runtime.EffortDefault}})
	sent, catalogs := len(h.gateway.requests()), h.catalog.Load()
	_, err := h.rt.Run(deadline(t), choice, nil)
	if dup := lifeRefusal(t, err, runtime.RefusedDuplicate); dup.RunID != second.RunID || dup.Outcome != "completed" {
		t.Errorf("durable receipt = %+v, want %s", dup, second.RunID)
	}
	for name, changed := range map[string]func(*runtime.Request){
		"upstream":      func(r *runtime.Request) { r.Model.Upstream = "another" },
		"model":         func(r *runtime.Request) { r.Model.Model = "unknown-to-catalog" },
		"effort":        func(r *runtime.Request) { r.Model.Effort = "high" },
		"omit upstream": func(r *runtime.Request) { r.Model.Upstream = "" },
		"omit model":    func(r *runtime.Request) { r.Model.Model = "" },
		"omit effort":   func(r *runtime.Request) { r.Model.Effort = "" },
		"change pin":    func(r *runtime.Request) { r.ExpectedRunID = third.RunID },
		"omit pin":      func(r *runtime.Request) { r.ExpectedRunID = "" },
	} {
		retry := choice
		changed(&retry)
		if _, err := h.rt.Run(deadline(t), retry, nil); !errors.Is(err, runtime.ErrRequestReused) {
			t.Errorf("%s: retry = %v, want ErrRequestReused", name, err)
		}
	}
	if len(h.gateway.requests()) != sent || h.catalog.Load() != catalogs {
		t.Errorf("retries contacted gateway: %d inference requests, %d catalog lookups", len(h.gateway.requests())-sent, h.catalog.Load()-catalogs)
	}
}

func TestSavedTurnRefusesEndpointAndWorkspaceChangesBeforeCatalog(t *testing.T) {
	h := newSettingsHost(t, allEfforts("first-model"), map[string]string{"SOMA_MODEL": "first-model"})
	other := newSettingsHost(t, allEfforts("second-model"), nil)
	_, first := lifeComplete(t, h.rt, runtime.Request{Prompt: "private prior prompt"})
	change := runtime.Request{Prompt: "continue", Conversation: first.ConversationID, Model: inference.Config{
		Endpoint: other.gateway.srv.URL, Upstream: "second", Model: "second-model", Effort: "low",
	}}
	if _, err := h.rt.Run(deadline(t), change, nil); !errors.Is(err, history.ErrMismatch) {
		t.Errorf("endpoint change = %v, want mismatch", err)
	}
	foreign := runtime.New(runtime.Options{DataDir: h.dataDir, Workspace: other.workspace, Environment: func(key string) string {
		return map[string]string{"SOMA_URL": h.gateway.srv.URL, "SOMA_TOKEN": "fixture-token"}[key]
	}})
	change.Model.Endpoint = ""
	if _, err := foreign.Run(deadline(t), change, nil); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("workspace change = %v, want not found", err)
	}
	if other.catalog.Load() != 0 || h.catalog.Load() != 0 || len(other.gateway.requests()) != 0 || len(h.gateway.requests()) != 1 {
		t.Error("refused turn contacted a gateway")
	}
	if turns, err := h.rt.Turns(t.Context(), first.ConversationID); err != nil || len(turns) != 1 {
		t.Errorf("refused change recorded %d turns, %v", len(turns), err)
	}
}

func TestSavedTurnTargetChangeWaitsForActiveRunToFinish(t *testing.T) {
	h := newSettingsHost(t, allEfforts("first-model", "second-model"), map[string]string{"SOMA_MODEL": "first-model"})
	gate := lifeNewGate()
	h.gateway.step = lifeStep(gate)
	req := runtime.Request{Prompt: lifeHold, RequestID: "active"}
	working := lifeStart(t, h.rt, req, gate)
	first := working.seen.accepted(t)
	switchTarget := runtime.Request{Prompt: "switch", Conversation: first.ConversationID, RequestID: "later",
		Model: inference.Config{Upstream: "second", Model: "second-model", Effort: "low"}}
	_, err := h.rt.Run(deadline(t), switchTarget, nil)
	if refusal := lifeRefusal(t, err, runtime.RefusedConversationLive); refusal.RunID != first.RunID {
		t.Errorf("refusal = %+v, want %s", refusal, first.RunID)
	}
	_, err = h.rt.Run(deadline(t), req, nil)
	if receipt := lifeRefusal(t, err, runtime.RefusedDuplicate); receipt.RunID != first.RunID {
		t.Errorf("receipt = %+v, want %s", receipt, first.RunID)
	}
	if h.catalog.Load() != 0 || len(h.gateway.requests()) != 1 {
		t.Fatal("switch or retry contacted a gateway while the original run was active")
	}
	if done, err := working.finish(t, gate); err != nil || done.Model != "first-model" {
		t.Fatalf("original run was changed: %+v, %v", done, err)
	}
	_, second := lifeComplete(t, h.rt, switchTarget)
	if second.ConversationID != first.ConversationID || second.FollowsRunID != first.RunID || second.SideOf != "" {
		t.Errorf("switch did not continue the original conversation: %+v", second)
	}
}

// setting is one line of a settings file.
func setting(key, value string) string { return fmt.Sprintf("%s = %q\n", key, value) }
