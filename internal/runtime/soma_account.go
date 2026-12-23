package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	"github.com/cheetahbyte/project-callosum/internal/config"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// somaAccountFile holds the last known preferences of the connection's Soma
// account, for offline views and for work while Soma does not provide them.
const somaAccountFile = "soma-account.json"

type somaAccount struct {
	// Credential is a digest of the connection the preferences were read
	// with. Another account never inherits them.
	Credential string `json:"credential"`
	Upstream   string `json:"upstream,omitempty"`
	Model      string `json:"model,omitempty"`
	Effort     string `json:"effort,omitempty"`
}

func (c somaConnection) digest() string {
	text := c.Endpoint + "\n" + c.Token
	if c.Thumbprint != "" {
		text += "\n" + c.Thumbprint
	}
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// readSomaAccount returns the last known preferences of conn's account. They
// are only a copy, so an unusable file counts as none.
func readSomaAccount(dataDir string, conn somaConnection) *config.Account {
	f, err := os.Open(filepath.Join(dataDir, somaAccountFile)) //nolint:gosec // The path is a fixed file of the data directory.
	if err != nil {
		return &config.Account{}
	}
	defer func() { _ = f.Close() }()
	var saved somaAccount
	if json.NewDecoder(io.LimitReader(f, maxSomaConnection)).Decode(&saved) != nil || saved.Credential != conn.digest() {
		return &config.Account{}
	}
	return &config.Account{Upstream: saved.Upstream, Model: saved.Model, Effort: saved.Effort}
}

// withAccount returns eff, resolved for req, with the current preferences of
// the connection's account where they can matter: saved work keeps its target.
// If Soma does not provide them, eff keeps the last known ones. An ephemeral
// run writes nothing.
func (rt *Runtime) withAccount(ctx context.Context, eff config.Effective, req Request) config.Effective {
	open := func(s config.Setting) bool {
		return s.Source == config.SourceAccount || s.Source == config.SourceDefault
	}
	saved := req.Conversation != "" || req.AskDuring != "" || req.HandoffOf != ""
	if saved || eff.Endpoint.Source != config.SourceConnection || !open(eff.Upstream) && !open(eff.Model) && !open(eff.Effort) {
		return eff
	}
	conn, err := readSomaConnection(rt.opt.DataDir)
	if err != nil || conn == nil || conn.Endpoint != eff.Endpoint.Value {
		return eff // The run reads the connection again for its token and reports this.
	}
	if account, ok := rt.fetchAccount(ctx, *conn, !req.Ephemeral); ok {
		if current, err := rt.resolveSettings(req.Model, &account); err == nil {
			return current
		}
	}
	return eff
}

func (rt *Runtime) fetchAccount(ctx context.Context, conn somaConnection, save bool) (config.Account, bool) {
	cfg, err := rt.connectionConfig(conn)
	if err != nil {
		return config.Account{}, false
	}
	p, ok := inference.ReadPreferences(ctx, cfg)
	if !ok {
		return config.Account{}, false
	}
	account := config.Account{Upstream: p.Upstream, Model: p.Model, Effort: p.Effort}
	if save && account != *readSomaAccount(rt.opt.DataDir, conn) {
		// Best effort: without the copy, later work asks Soma again.
		_ = writePrivate(rt.opt.DataDir, somaAccountFile, somaAccount{
			Credential: conn.digest(), Upstream: p.Upstream, Model: p.Model, Effort: p.Effort,
		})
	}
	return account, true
}

// connectedTarget names the target of a main chat message in choice when the
// message has none and the Soma connection or its account does.
func (rt *Runtime) connectedTarget(ctx context.Context, choice inference.Config) inference.Config {
	if choice.Endpoint != "" || choice.Token != "" || choice.Upstream != "" || choice.Model != "" {
		return choice
	}
	eff, err := rt.loadSettings(choice)
	if err != nil {
		return choice // the run reports settings it cannot use
	}
	eff = rt.withAccount(ctx, eff, Request{Model: choice})
	if eff.Model.Source != config.SourceConnection && eff.Model.Source != config.SourceAccount {
		return choice
	}
	choice.Upstream, choice.Model, choice.Effort = eff.Upstream.Value, eff.Model.Value, eff.Effort.Value
	return choice
}
