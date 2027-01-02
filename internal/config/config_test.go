package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/config"
)

type layout struct{ home, workspace string }

func newLayout(t *testing.T) layout {
	t.Helper()
	return layout{home: t.TempDir(), workspace: t.TempDir()}
}

func (l layout) user(t *testing.T, content string) {
	t.Helper()
	write(t, filepath.Join(l.home, "config.toml"), content)
}

func (l layout) project(t *testing.T, content string) {
	t.Helper()
	write(t, filepath.Join(l.workspace, ".callosum", "config.toml"), content)
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (l layout) input(env map[string]string) config.Input {
	return config.Input{Workspace: l.workspace, Home: l.home, Getenv: func(k string) string { return env[k] }}
}

func TestPrecedenceIsCLIThenEnvironmentThenProjectThenUserThenDefault(t *testing.T) {
	const userFile = "endpoint = \"https://user.example\"\nupstream = \"user-up\"\nmodel = \"user-model\"\neffort = \"low\"\n"
	const projectFile = "model = \"project-model\"\neffort = \"medium\"\n"
	env := map[string]string{"SOMA_MODEL": "env-model", "CALLOSUM_EFFORT": "high"}
	for _, tc := range []struct {
		name          string
		user, project string
		env           map[string]string
		model, effort string
		wantModel     config.Setting
		wantEffort    config.Setting
	}{
		{name: "built-in", wantModel: config.Setting{Source: config.SourceDefault}, wantEffort: config.Setting{Value: "default", Source: config.SourceDefault}},
		{name: "user", user: userFile, wantModel: config.Setting{Value: "user-model", Source: config.SourceUser}, wantEffort: config.Setting{Value: "low", Source: config.SourceUser}},
		{name: "project over user", user: userFile, project: projectFile,
			wantModel: config.Setting{Value: "project-model", Source: config.SourceProject}, wantEffort: config.Setting{Value: "medium", Source: config.SourceProject}},
		{name: "environment over project", user: userFile, project: projectFile, env: env,
			wantModel: config.Setting{Value: "env-model", Source: config.SourceEnv}, wantEffort: config.Setting{Value: "high", Source: config.SourceEnv}},
		{name: "command line over environment", user: userFile, project: projectFile, env: env, model: "cli-model", effort: "xhigh",
			wantModel: config.Setting{Value: "cli-model", Source: config.SourceRequest}, wantEffort: config.Setting{Value: "xhigh", Source: config.SourceRequest}},
		{name: "settings resolve independently", user: userFile, project: "effort = \"off\"\n", model: "cli-model",
			wantModel: config.Setting{Value: "cli-model", Source: config.SourceRequest}, wantEffort: config.Setting{Value: "off", Source: config.SourceProject}},
		{name: "an explicit default effort hides lower layers", user: userFile, project: "effort = \"default\"\n",
			wantModel: config.Setting{Value: "user-model", Source: config.SourceUser}, wantEffort: config.Setting{Value: "default", Source: config.SourceProject}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newLayout(t)
			if tc.user != "" {
				l.user(t, tc.user)
			}
			if tc.project != "" {
				l.project(t, tc.project)
			}
			in := l.input(tc.env)
			in.Model, in.Effort = tc.model, tc.effort
			got, err := config.Load(in)
			if err != nil {
				t.Fatal(err)
			}
			if got.Model != tc.wantModel || got.Effort != tc.wantEffort {
				t.Errorf("model %+v effort %+v, want %+v %+v", got.Model, got.Effort, tc.wantModel, tc.wantEffort)
			}
		})
	}
}

func TestEndpointAndUpstreamComeFromEnvironmentOrUserFileOnly(t *testing.T) {
	l := newLayout(t)
	l.user(t, "endpoint = \"https://user.example\"\nupstream = \"user-up\"\n")
	got, err := config.Load(l.input(map[string]string{"SOMA_UPSTREAM": "env-up", "SOMA_TOKEN": "secret-token"}))
	if err != nil {
		t.Fatal(err)
	}
	if got.Endpoint != (config.Setting{Value: "https://user.example", Source: config.SourceUser}) ||
		got.Upstream != (config.Setting{Value: "env-up", Source: config.SourceEnv}) || !got.TokenSet {
		t.Errorf("got %+v", got)
	}
	if got.User.Status != config.StatusLoaded || got.Project.Status != config.StatusAbsent ||
		got.Project.Path != filepath.Join(l.workspace, ".callosum", "config.toml") || got.User.Path != filepath.Join(l.home, "config.toml") {
		t.Errorf("files %+v %+v", got.User, got.Project)
	}
}

func TestProjectFileCannotSetTargetCredentialsOrAuthority(t *testing.T) {
	for _, key := range []string{"endpoint", "upstream", "token", "shell_pass_env", "allow-write", "allow_native", "access", "timeout"} {
		t.Run(key, func(t *testing.T) {
			l := newLayout(t)
			l.project(t, "model = \"m\"\n"+key+" = \"private-value\"\n")
			_, err := config.Load(l.input(nil))
			fe, ok := errors.AsType[*config.FileError](err)
			if !ok || fe.Path != filepath.Join(l.workspace, ".callosum", "config.toml") {
				t.Fatalf("err = %v, want a FileError for the project file", err)
			}
			if !strings.Contains(err.Error(), "only model and effort") || !strings.Contains(err.Error(), key) || strings.Contains(err.Error(), "private-value") {
				t.Errorf("message %q", err)
			}
		})
	}
}

func TestUserFileNeverSuppliesTheToken(t *testing.T) {
	l := newLayout(t)
	l.user(t, "token = \"private-value\"\n")
	_, err := config.Load(l.input(nil))
	if err == nil || !strings.Contains(err.Error(), "SOMA_TOKEN") || strings.Contains(err.Error(), "private-value") {
		t.Fatalf("err = %v", err)
	}
}

func TestUserFileShellPassEnvValidation(t *testing.T) {
	l := newLayout(t)
	l.user(t, "shell_pass_env = [\"GH_TOKEN\", \"DEEPSEEK_API_KEY\", \"GH_TOKEN\"]\n")
	got, err := config.Load(l.input(nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.ShellPassEnv) != 2 || got.ShellPassEnv[0] != "GH_TOKEN" || got.ShellPassEnv[1] != "DEEPSEEK_API_KEY" {
		t.Fatalf("ShellPassEnv = %q", got.ShellPassEnv)
	}

	for _, tc := range []struct{ name, content, want string }{
		{"not a list", "shell_pass_env = \"GH_TOKEN\"\n", "must be a list"},
		{"non-string entry", "shell_pass_env = [1]\n", "valid environment variable names"},
		{"empty entry", "shell_pass_env = [\"\"]\n", "valid environment variable names"},
		{"equals sign", "shell_pass_env = [\"A=B\"]\n", "valid environment variable names"},
		{"soma token", "shell_pass_env = [\"SOMA_TOKEN\"]\n", "protected runtime variables"},
		{"callosum var", "shell_pass_env = [\"CALLOSUM_HOME\"]\n", "protected runtime variables"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newLayout(t)
			l.user(t, tc.content)
			if _, err := config.Load(l.input(nil)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestInvalidFilesAreRefusedWithoutEchoingTheirContent(t *testing.T) {
	for _, tc := range []struct{ name, content, want string }{
		{"syntax", "model = \"m\"\nprivate-value = = 1\n", "line 2"},
		{"unknown key", "private_key_name = \"private-value\"\n", "unknown setting"},
		{"not a string", "model = 7\n", "must be a string"},
		{"effort name", "effort = \"private-value\"\n", "effort must be one of"},
		{"blank model", "model = \" \"\n", "model"},
		{"control character", "model = \"a\\u0007b\"\n", "model"},
		{"table", "[model]\nname = \"private-value\"\n", "must be a string"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newLayout(t)
			l.user(t, tc.content)
			_, err := config.Load(l.input(nil))
			if _, ok := errors.AsType[*config.FileError](err); !ok {
				t.Fatalf("err = %v, want a FileError", err)
			}
			if !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private-value") {
				t.Errorf("message %q, want %q and no file content", err, tc.want)
			}
		})
	}
}

func TestProjectFileMustBeARegularBoundedFile(t *testing.T) {
	t.Run("symlink", func(t *testing.T) {
		l := newLayout(t)
		outside := filepath.Join(t.TempDir(), "outside.toml")
		write(t, outside, "model = \"outside-model\"\n")
		if err := os.MkdirAll(filepath.Join(l.workspace, ".callosum"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(l.workspace, ".callosum", "config.toml")); err != nil {
			t.Skip("symlinks unavailable:", err)
		}
		if _, err := config.Load(l.input(nil)); err == nil || !strings.Contains(err.Error(), "regular file") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("too large", func(t *testing.T) {
		l := newLayout(t)
		l.project(t, "model = \"m\"\n"+strings.Repeat("# padding\n", config.MaxFileBytes/10+1))
		if _, err := config.Load(l.input(nil)); err == nil || !strings.Contains(err.Error(), "65536") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("parent directories are not searched", func(t *testing.T) {
		l := newLayout(t)
		l.project(t, "model = \"parent-model\"\n")
		child := filepath.Join(l.workspace, "sub")
		if err := os.Mkdir(child, 0o700); err != nil {
			t.Fatal(err)
		}
		in := l.input(nil)
		in.Workspace = child
		got, err := config.Load(in)
		if err != nil || got.Model.Value != "" || got.Project.Status != config.StatusAbsent {
			t.Fatalf("got %+v, %v", got, err)
		}
	})
}

func TestMissingHomeMeansNoUserFile(t *testing.T) {
	l := newLayout(t)
	in := l.input(nil)
	in.Home = ""
	got, err := config.Load(in)
	if err != nil || got.User.Status != config.StatusUnavailable || got.User.Path != "" {
		t.Fatalf("got %+v, %v", got.User, err)
	}
}

func TestInvalidCommandLineAndEnvironmentValues(t *testing.T) {
	l := newLayout(t)
	in := l.input(map[string]string{"CALLOSUM_EFFORT": "private-value"})
	if _, err := config.Load(in); err == nil || !strings.Contains(err.Error(), "CALLOSUM_EFFORT") || strings.Contains(err.Error(), "private-value") {
		t.Errorf("environment: %v", err)
	}
	in = l.input(nil)
	in.Effort = "extreme"
	if _, err := config.Load(in); err == nil || !strings.Contains(err.Error(), "--effort") {
		t.Errorf("command line: %v", err)
	}
}

func effective(model string, source config.Source) config.Effective {
	return config.Effective{
		Endpoint: config.Setting{Value: "https://soma.example", Source: config.SourceEnv},
		Upstream: config.Setting{Value: "up", Source: config.SourceUser},
		Model:    config.Setting{Value: model, Source: source},
		Effort:   config.Setting{Value: "high", Source: config.SourceUser},
		TokenSet: true,
	}
}

func TestASavedConversationKeepsItsModel(t *testing.T) {
	for _, tc := range []struct {
		name      string
		model     string
		source    config.Source
		handoff   bool
		want      config.Setting
		from      string
		allow     bool
		refused   bool
		refusedBy string
	}{
		{name: "no model configured", source: config.SourceDefault, want: config.Setting{Value: "saved", Source: config.SourceConversation}},
		{name: "user file default yields", model: "other", source: config.SourceUser, want: config.Setting{Value: "saved", Source: config.SourceConversation}},
		{name: "project file default yields", model: "other", source: config.SourceProject, want: config.Setting{Value: "saved", Source: config.SourceConversation}},
		{name: "project file default yields on handoff", model: "other", source: config.SourceProject, handoff: true,
			want: config.Setting{Value: "saved", Source: config.SourceConversation}},
		{name: "same model from the environment", model: "saved", source: config.SourceEnv, want: config.Setting{Value: "saved", Source: config.SourceConversation}},
		{name: "environment default yields", model: "other", source: config.SourceEnv, want: config.Setting{Value: "saved", Source: config.SourceConversation}},
		{name: "environment default yields on handoff", model: "other", source: config.SourceEnv, handoff: true,
			want: config.Setting{Value: "saved", Source: config.SourceConversation}},
		{name: "same model from the command line on handoff", model: "saved", source: config.SourceRequest, handoff: true, allow: true,
			want: config.Setting{Value: "saved", Source: config.SourceRequest}},
		{name: "another model from the command line", model: "other", source: config.SourceRequest, refused: true, refusedBy: "requested"},
		{name: "another model from the command line on handoff switches", model: "other", source: config.SourceRequest, handoff: true,
			want: config.Setting{Value: "other", Source: config.SourceRequest}, from: "saved", allow: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := effective(tc.model, tc.source).KeepModel("saved", tc.handoff)
			if tc.refused {
				me, ok := errors.AsType[*config.ModelMismatchError](err)
				if !ok || me.Saved != "saved" || me.Chosen != "other" || !strings.Contains(err.Error(), tc.refusedBy) {
					t.Fatalf("err = %v, want a mismatch naming %s", err, tc.refusedBy)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Model != tc.want || got.SwitchedFrom != tc.from || got.SwitchModel != tc.allow {
				t.Errorf("got model %+v from %q allow %t", got.Model, got.SwitchedFrom, got.SwitchModel)
			}
			if got.Effort.Value != "high" || got.Upstream.Value != "up" {
				t.Errorf("other settings changed: %+v", got.Effective)
			}
		})
	}
}

func TestRequireNamesTheFirstMissingSetting(t *testing.T) {
	full := effective("m", config.SourceUser)
	if err := full.Require(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		setting string
		clear   func(*config.Effective)
		hint    string
	}{
		{"endpoint", func(e *config.Effective) { e.Endpoint = config.Setting{} }, "SOMA_URL"},
		{"token", func(e *config.Effective) { e.TokenSet = false }, "SOMA_TOKEN"},
		{"upstream", func(e *config.Effective) { e.Upstream = config.Setting{} }, "SOMA_UPSTREAM"},
		{"model", func(e *config.Effective) { e.Model = config.Setting{} }, "--model"},
	} {
		e := full
		tc.clear(&e)
		me, ok := errors.AsType[*config.MissingError](e.Require())
		if !ok || me.Setting != tc.setting || !strings.Contains(me.Error(), tc.hint) {
			t.Errorf("%s: err = %v", tc.setting, e.Require())
		}
	}
}

func TestInferenceTargetCarriesTheEffortOrNone(t *testing.T) {
	e := effective("m", config.SourceUser)
	got := e.Inference("token-value")
	if got.Endpoint != "https://soma.example" || got.Upstream != "up" || got.Model != "m" || got.Token != "token-value" || got.Effort != "high" {
		t.Errorf("target %+v", got)
	}
	e.Effort = config.Setting{Value: config.EffortDefault, Source: config.SourceDefault}
	if got := e.Inference("t"); got.Effort != "" {
		t.Errorf("default effort sent as %q", got.Effort)
	}
}

func TestShownEndpointHidesEmbeddedCredentials(t *testing.T) {
	for endpoint, shown := range map[string]bool{
		"https://soma.example/base":           true,
		"https://user:private@soma.example":   false,
		"https://soma.example/?key=private":   false,
		"https://soma.example/#private":       false,
		"https://soma.example/%zz-unparsable": false,
	} {
		e := config.Effective{Endpoint: config.Setting{Value: endpoint, Source: config.SourceEnv}}
		got, ok := e.ShownEndpoint()
		if ok != shown || strings.Contains(got, "private") || shown && got != endpoint {
			t.Errorf("%s: shown %q %t", endpoint, got, ok)
		}
	}
}

func TestNamesWithControlCharactersAreRefusedByLayer(t *testing.T) {
	l := newLayout(t)
	in := l.input(nil)
	in.Model = "bad\x07private"
	if _, err := config.Load(in); err == nil || !strings.Contains(err.Error(), "--model") || strings.Contains(err.Error(), "private") {
		t.Errorf("command line: %v", err)
	}
	for _, key := range []string{"SOMA_MODEL", "SOMA_UPSTREAM"} {
		if _, err := config.Load(l.input(map[string]string{key: "bad\x07private"})); err == nil || !strings.Contains(err.Error(), key) || strings.Contains(err.Error(), "private") {
			t.Errorf("%s: %v", key, err)
		}
	}
}

func TestTheRequestSuppliesTheTargetOverEveryOtherLayer(t *testing.T) {
	l := newLayout(t)
	l.user(t, "endpoint = \"https://user.example\"\nupstream = \"user-up\"\n")
	in := l.input(map[string]string{"SOMA_URL": "https://env.example", "SOMA_UPSTREAM": "env-up"})
	in.Endpoint, in.Upstream, in.TokenSet = "https://request.example", "request-up", true
	got, err := config.Load(in)
	if err != nil {
		t.Fatal(err)
	}
	want := config.Setting{Value: "https://request.example", Source: config.SourceRequest}
	if got.Endpoint != want || got.Upstream != (config.Setting{Value: "request-up", Source: config.SourceRequest}) || !got.TokenSet {
		t.Errorf("got endpoint %+v upstream %+v token %t", got.Endpoint, got.Upstream, got.TokenSet)
	}
}

func TestWithoutAWorkspaceThereIsNoProjectFile(t *testing.T) {
	l := newLayout(t)
	t.Chdir(l.workspace)
	l.project(t, "model = \"project-model\"\n")
	in := l.input(nil)
	in.Workspace = ""
	got, err := config.Load(in)
	if err != nil || got.Project.Status != config.StatusUnavailable || got.Model.Value != "" {
		t.Fatalf("got %+v model %+v, %v", got.Project, got.Model, err)
	}
}

func TestAccountPreferencesAreTheLowestLayer(t *testing.T) {
	account := config.Account{Upstream: "account-up", Model: "account-model", Effort: "high"}
	setting := func(value string, source config.Source) config.Setting {
		return config.Setting{Value: value, Source: source}
	}
	type want struct{ upstream, model, effort config.Setting }
	follows := want{setting("account-up", config.SourceAccount), setting("account-model", config.SourceAccount), setting("high", config.SourceAccount)}
	none := setting(config.EffortDefault, config.SourceDefault)
	for _, tc := range []struct {
		name string
		edit func(*config.Input)
		user string
		want want
	}{
		{name: "nothing else is set", want: follows},
		{name: "a chosen effort keeps the model", edit: func(in *config.Input) { in.Effort = "low" },
			want: want{follows.upstream, follows.model, setting("low", config.SourceRequest)}},
		{name: "a chosen model drops the effort meant for another", edit: func(in *config.Input) { in.Model = "mine" },
			want: want{follows.upstream, setting("mine", config.SourceRequest), none}},
		{name: "a chosen upstream drops the model of another", edit: func(in *config.Input) { in.Upstream = "mine" },
			want: want{setting("mine", config.SourceRequest), setting("", config.SourceDefault), none}},
		{name: "a settings file is an override", user: "upstream = \"user-up\"\nmodel = \"user-model\"\n",
			want: want{setting("user-up", config.SourceUser), setting("user-model", config.SourceUser), none}},
		{name: "the runtime's own choice is an override", edit: func(in *config.Input) {
			in.Connection.Upstream, in.Connection.Model, in.Connection.Effort = "own-up", "own-model", "low"
		}, want: want{setting("own-up", config.SourceConnection), setting("own-model", config.SourceConnection), setting("low", config.SourceConnection)}},
		{name: "an effort without a model applies to any", edit: func(in *config.Input) {
			in.Connection.Account = config.Account{Effort: "high"}
			in.Upstream, in.Model = "up", "m"
		}, want: want{setting("up", config.SourceRequest), setting("m", config.SourceRequest), follows.effort}},
		{name: "another endpoint has no such account", edit: func(in *config.Input) { in.Endpoint = "https://other.example" },
			want: want{setting("", config.SourceDefault), setting("", config.SourceDefault), none}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newLayout(t)
			if tc.user != "" {
				l.user(t, tc.user)
			}
			in := l.input(nil)
			in.Connection = &config.Connection{Endpoint: "https://soma.example", Account: account}
			if tc.edit != nil {
				tc.edit(&in)
			}
			got, err := config.Load(in)
			if err != nil {
				t.Fatal(err)
			}
			if (want{got.Upstream, got.Model, got.Effort}) != tc.want {
				t.Errorf("got %+v %+v %+v, want %+v", got.Upstream, got.Model, got.Effort, tc.want)
			}
		})
	}
}
