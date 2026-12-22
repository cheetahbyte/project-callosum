package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/project-callosum/internal/terminal"
)

// This file is the command's whole part in settings and skills: flags,
// the two listings and the wording of events and refusals. The runtime
// owns target resolution and activates skills.

// maxShownDescription is the most characters of a skill description a
// listing shows.
const maxShownDescription = 200

// choice is what a command line itself chooses of settings and skills.
type choice struct {
	upstream, model, effort string
	skills                  []string
	attachments             []string
}

// skillFlags collects repeated --skill flags.
type skillFlags []string

func (s *skillFlags) String() string { return strings.Join(*s, ",") }

func (s *skillFlags) Set(name string) error {
	*s = append(*s, name)
	return nil
}

// attachFlags collects repeated --attach flags as absolute paths.
type attachFlags []string

func (a *attachFlags) String() string { return strings.Join(*a, ",") }

func (a *attachFlags) Set(path string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("blank path")
	}
	path, err := filepath.Abs(path)
	*a = append(*a, path)
	return err
}

// single returns the one selection of a chat command, or no selection.
func (s skillFlags) single() string {
	if len(s) == 1 {
		return s[0]
	}
	return ""
}

// misusedChoice rejects target and effort flags where no model request is
// sent, a blank one anywhere, and --skill where no agent run starts: agent
// is a prompt, a continuation or a handoff, saved or ephemeral.
func misusedChoice(c command, set map[string]bool, agent bool) bool {
	target := set["upstream"] || set["model"] || set["effort"]
	switch {
	case set["upstream"] && strings.TrimSpace(c.upstream) == "", set["model"] && strings.TrimSpace(c.model) == "", set["effort"] && strings.TrimSpace(c.effort) == "":
		return true
	case (set["skill"] || set["attach"]) && !agent:
		return true
	case c.sub == "config":
		// The view takes only the settings a command line can choose.
		others := len(set)
		for _, name := range []string{"upstream", "model", "effort"} {
			if set[name] {
				others--
			}
		}
		return others > 0
	case c.sub == "skills":
		return len(set) > 0
	case c.sub == "ask":
		return set["upstream"]
	default:
		return target && !agent
	}
}

// request is c's choice as the request's part of the model configuration.
func (c choice) request(budget inference.Budget) inference.Config {
	return inference.Config{Upstream: c.upstream, Model: c.model, Effort: c.effort, Budget: budget, Activity: os.Getenv(activityEnv) == "stderr"}
}

// environment supplies the Soma settings of this process's environment to
// the runtime as defaults.
func environment(key string) string { return os.Getenv(key) }

// userHome is the home directory that holds the user's skills, or "".
func userHome() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

// showSettings prints the settings in effect with the source of each. It
// contacts nothing, opens no history and never prints the token or an
// endpoint that embeds a credential.
func showSettings(rt *runtime.Runtime, c choice, out, errOut io.Writer) int {
	s, err := rt.Settings(c.request(inference.Budget{}))
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", errText(err))
		return 2
	}
	if _, err := io.WriteString(out, settingsText(s)); err != nil {
		return 1
	}
	return 0
}

// settingsText is the listing of s, one setting per line.
func settingsText(s runtime.Settings) string {
	var b strings.Builder
	_, _ = fmt.Fprintf(&b, "workspace=%s\n", quotedOr(s.Workspace, "unresolved"))
	_, _ = fmt.Fprintf(&b, "user_config=%s status=%s\n", quotedOr(s.UserFile.Path, "none"), s.UserFile.Status)
	_, _ = fmt.Fprintf(&b, "project_config=%s status=%s\n", quotedOr(s.ProjectFile.Path, "none"), s.ProjectFile.Status)
	endpoint := quotedOr(s.Endpoint.Value, "unset")
	if s.EndpointRedacted {
		endpoint = "redacted"
	}
	_, _ = fmt.Fprintf(&b, "endpoint=%s source=%s\n", endpoint, s.Endpoint.Source)
	_, _ = fmt.Fprintf(&b, "upstream=%s source=%s\n", quotedOr(s.Upstream.Value, "unset"), s.Upstream.Source)
	_, _ = fmt.Fprintf(&b, "model=%s source=%s\n", quotedOr(s.Model.Value, "unset"), s.Model.Source)
	_, _ = fmt.Fprintf(&b, "effort=%s source=%s\n", s.Effort.Value, s.Effort.Source)
	token, source := "unset", "default"
	if s.TokenSet {
		token, source = "set", "env"
		if s.Endpoint.Source == "connection" {
			source = "connection"
		}
	}
	_, _ = fmt.Fprintf(&b, "token=%s source=%s\n", token, source)
	return b.String()
}

// quotedOr quotes a value, or returns the bare word for a blank one, so
// that a value spelled like the word stays distinguishable.
func quotedOr(v, word string) string {
	if v == "" {
		return word
	}
	return fmt.Sprintf("%q", v)
}

// settingsLine is the one line a run reports about its settings.
func settingsLine(s runtime.Settings) string {
	return fmt.Sprintf("settings endpoint_source=%s upstream=%q upstream_source=%s model=%q model_source=%s effort=%s effort_source=%s",
		s.Endpoint.Source, s.Upstream.Value, s.Upstream.Source, s.Model.Value, s.Model.Source, s.Effort.Value, s.Effort.Source)
}

// skillLine is the line a run reports about a skill it activated.
func skillLine(s runtime.ActiveSkill) string {
	return fmt.Sprintf("skill=loaded name=%s source=%s path=%s bytes=%d sha256=%s trust=untrusted", s.Name, s.Source, s.Path, s.Bytes, s.SHA256)
}

// showSkills prints every skill of the workspace and the user. It reads
// only skill files, contacts no model and records nothing.
func showSkills(rt *runtime.Runtime, out, errOut io.Writer) int {
	if err := writeSkills(rt, out, errOut); err != nil {
		return 1
	}
	return 0
}

// writeSkills writes the listing to out and remarks to diag.
func writeSkills(rt *runtime.Runtime, out, diag io.Writer) error {
	list, problems := rt.Skills()
	for _, p := range problems {
		_, _ = fmt.Fprintf(diag, "skills root=%s unreadable=%s\n", p.Source, p.Reason)
	}
	if len(list) == 0 {
		_, _ = fmt.Fprintln(diag, "No skills in .agents/skills or ~/.agents/skills.")
		return nil
	}
	for _, s := range list {
		line := fmt.Sprintf("skill=%s source=%s path=%s", s.Name, s.Source, s.Path)
		if s.Unusable != "" {
			line += " unusable=" + s.Unusable
		} else {
			line += fmt.Sprintf(" bytes=%d invocation=explicit", s.Size)
		}
		if s.ShadowedBy != "" {
			line += " shadowed_by=" + s.ShadowedBy
		}
		if s.Unusable == "" {
			line += fmt.Sprintf(" description=%q", shorten(s.Description, maxShownDescription))
		}
		if _, err := fmt.Fprintln(out, line); err != nil {
			return errWrite
		}
	}
	return nil
}

// shorten cuts s to at most n characters for display.
func shorten(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// choiceRefusal words the refusals about settings and skills with the
// flags and commands of this client, or returns "".
func choiceRefusal(r *runtime.RefusalError) string {
	switch r.Reason {
	case runtime.RefusedModel:
		if r.Conversation != "" {
			return fmt.Sprintf("cannot continue conversation %s: %s", r.Conversation, r.Detail)
		}
		return fmt.Sprintf("cannot ask during run %s: %s", r.RunID, r.Detail)
	case runtime.RefusedEffort:
		return r.Detail + "; an effort is never replaced or dropped silently: choose one the model supports with --effort, or --effort default to send none"
	case runtime.RefusedSkill:
		return r.Detail + " (see: callosum skills)"
	default:
		return ""
	}
}

// Settings implements terminal.Configurable: the settings in effect in
// workspace for a session that chose c.
func (p *inProcess) Settings(ctx context.Context, workspace, conversation string, c terminal.Choice, out io.Writer) error {
	rt := p.runtime(workspace)
	s, err := rt.Settings(inference.Config{Upstream: c.Upstream, Model: c.Model, Effort: c.Effort})
	if err != nil {
		return errors.New(errText(err))
	}
	if conversation != "" && (c.Upstream == "" || c.Model == "") {
		// Use the latest run rather than the environment or project
		// defaults, which may have changed since that turn.
		inspect, cancel := context.WithTimeout(ctx, inspectTimeout)
		defer cancel()
		turns, err := rt.Turns(inspect, conversation)
		if err != nil {
			return errors.New(errText(err))
		}
		if len(turns) > 0 {
			run, err := rt.RunRecord(inspect, turns[len(turns)-1].RunID)
			if err != nil {
				return errors.New(errText(err))
			}
			if c.Upstream == "" {
				s.Upstream = runtime.Setting{Value: run.Upstream, Source: "conversation"}
			}
			if c.Model == "" {
				s.Model = runtime.Setting{Value: run.Model, Source: "conversation"}
			}
		}
	}
	if _, err := io.WriteString(out, settingsText(s)); err != nil {
		return errWrite
	}
	return nil
}

// Skills implements terminal.Configurable: the skills of workspace.
func (p *inProcess) Skills(_ context.Context, workspace string, out, diag io.Writer) error {
	return writeSkills(p.runtime(workspace), out, diag)
}

// runtime returns the runtime of the session for workspace, with the
// session's environment defaults and home.
func (p *inProcess) runtime(workspace string) *runtime.Runtime {
	return runtime.New(runtime.Options{DataDir: p.dataDir, Workspace: workspace, UserHome: p.home, Environment: p.env, Seams: seams})
}
