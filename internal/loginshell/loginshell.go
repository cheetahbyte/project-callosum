package loginshell

import (
	"context"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	FixedPATH              = "/usr/local/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin"
	Timeout                = 5 * time.Second
	keep                   = 5 * time.Minute
	MinRedactedSecretBytes = 8
	RedactedMarker         = "[redacted]"
)

type Environment struct {
	Env     []string
	Secrets []string
}

type Source struct {
	Shell   func(context.Context) string
	Home    func() string
	Timeout time.Duration

	mu     sync.Mutex
	read   time.Time
	cached []string
}

var Default = &Source{Shell: UserShell, Home: UserHome, Timeout: Timeout}

func UserHome() string {
	if u, err := user.Current(); err == nil {
		return u.HomeDir
	}
	return ""
}

func (s *Source) PATH(ctx context.Context) string {
	return strings.Join(AbsoluteEntries(value(s.lookup(ctx), "PATH")), string(os.PathListSeparator))
}

func (s *Source) AgentEnvironment(ctx context.Context) []string {
	return s.AgentEnvironmentWith(ctx, nil).Env
}

func (s *Source) AgentEnvironmentWith(ctx context.Context, passEnv []string) Environment {
	login, own := s.recent(ctx), os.Environ()
	path := agentPATH(value(login, "PATH"), value(own, "PATH"))
	env := make([]string, 0, len(login)+len(own)+3)
	at := map[string]int{}
	var secrets []string
	for _, entry := range slices.Concat(login, own) {
		name, val, _ := strings.Cut(entry, "=")
		if alwaysWithheld(name) {
			if name == "SOMA_TOKEN" && len(val) >= MinRedactedSecretBytes {
				secrets = append(secrets, val)
			}
			continue
		}
		if IsCredentialName(name) && !slices.Contains(passEnv, name) {
			if len(val) >= MinRedactedSecretBytes {
				secrets = append(secrets, val)
			}
			continue
		}
		if i, ok := at[name]; ok {
			env[i] = entry
			continue
		}
		at[name] = len(env)
		env = append(env, entry)
	}
	return Environment{
		Env:     append(env, "PATH="+path, "TERM=dumb", "CALLOSUM_AGENT_SHELL=1"),
		Secrets: normalizeSecrets(secrets),
	}
}

func (s *Source) recent(ctx context.Context) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.read.IsZero() || time.Since(s.read) > keep {
		env := s.lookup(ctx)
		if ctx.Err() != nil {
			return env
		}
		s.cached, s.read = env, time.Now()
	}
	return s.cached
}

func AlwaysWithheld(name string) bool {
	return alwaysWithheld(name)
}

func alwaysWithheld(name string) bool {
	switch name {
	case "", "PATH", "TERM", "PWD", "OLDPWD", "SHLVL", "_", "SOMA_TOKEN":
		return true
	}
	return strings.HasPrefix(name, "CALLOSUM_")
}

func IsCredentialName(name string) bool {
	if name == "" || name == "SSH_AUTH_SOCK" {
		return false
	}
	upper := strings.ToUpper(name)
	for _, sub := range []string{
		"SECRET", "TOKEN", "PASSWORD", "PASSWD", "PASSPHRASE", "CREDENTIAL",
		"API_KEY", "APIKEY", "ACCESS_KEY", "PRIVATE_KEY", "SIGNING_KEY", "ENCRYPTION_KEY", "MASTER_KEY",
	} {
		if strings.Contains(upper, sub) {
			return true
		}
	}
	if upper == "KEY" || strings.HasSuffix(upper, "_KEY") {
		return true
	}
	if upper == "AUTH" || strings.HasPrefix(upper, "AUTH_") || strings.HasSuffix(upper, "_AUTH") || strings.Contains(upper, "_AUTH_") {
		return true
	}
	return false
}

func RedactValues(s string, secrets []string) string {
	for _, secret := range normalizeSecrets(secrets) {
		s = strings.ReplaceAll(s, secret, RedactedMarker)
	}
	return s
}

func normalizeSecrets(secrets []string) []string {
	var out []string
	seen := make(map[string]struct{}, len(secrets))
	for _, secret := range secrets {
		if len(secret) < MinRedactedSecretBytes {
			continue
		}
		if _, ok := seen[secret]; ok {
			continue
		}
		seen[secret] = struct{}{}
		out = append(out, secret)
	}
	slices.SortFunc(out, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	return out
}

func agentPATH(login, own string) string {
	base := AbsoluteEntries(login)
	if len(base) == 0 {
		base = AbsoluteEntries(FixedPATH)
	}
	var dirs []string
	for _, dir := range slices.Concat(slices.DeleteFunc(AbsoluteEntries(own), func(dir string) bool { return slices.Contains(base, dir) }), base) {
		if !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return strings.Join(dirs, string(os.PathListSeparator))
}

func value(env []string, name string) string {
	for _, entry := range env {
		if v, ok := strings.CutPrefix(entry, name+"="); ok {
			return v
		}
	}
	return ""
}

func AbsoluteEntries(path string) []string {
	return slices.DeleteFunc(filepath.SplitList(path), func(dir string) bool { return !filepath.IsAbs(dir) })
}
