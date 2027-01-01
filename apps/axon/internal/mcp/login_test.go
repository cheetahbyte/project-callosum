package mcp

import (
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/testmcp"
)

type browser struct {
	t    *testing.T
	done bool
}

func (b *browser) Write(p []byte) (int, error) {
	for line := range strings.Lines(string(p)) {
		line = strings.TrimSpace(line)
		if b.done || !strings.HasPrefix(line, "http://") {
			continue
		}
		b.done = true
		resp, err := http.Get(line)
		if err != nil {
			b.t.Errorf("opening the sign-in page: %v", err)
			continue
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			b.t.Errorf("the sign-in page answered HTTP %d", resp.StatusCode)
		}
	}
	return len(p), nil
}

func TestLoginStoresCredentials(t *testing.T) {
	root := filepath.Join(isolatedConfigRoot(t), "axon")
	oauth := testmcp.NewOAuth()
	srv := testmcp.Start(testmcp.Options{Authorize: oauth.Valid, Extra: oauth})
	defer srv.Close()
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	other := `{"other":{"url":"http://other/mcp","tokenEndpoint":"http://other/token","clientId":"c","access":"keep"}}`
	if err := os.WriteFile(filepath.Join(root, "mcp-auth.json"), []byte(other), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := ServerConfig{Name: "web", URL: srv.URL}
	if err := Login(t.Context(), root, cfg, LoginOptions{Out: &browser{t: t}}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "mcp-auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file map[string]map[string]any
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	web := file["web"]
	access, _ := web["access"].(string)
	refresh, _ := web["refresh"].(string)
	expires, _ := web["expires"].(float64)
	if web["url"] != srv.URL || web["tokenEndpoint"] != strings.TrimSuffix(srv.URL, "/mcp")+"/token" || web["clientId"] != "client-1" ||
		!oauth.Valid("Bearer "+access) || refresh == "" || int64(expires) <= time.Now().UnixMilli() {
		t.Errorf("stored entry = %v", web)
	}
	if file["other"]["access"] != "keep" {
		t.Errorf("the entry of another server changed: %v", file["other"])
	}
	for _, name := range []string{"mcp-auth.json", "mcp-auth.lock"} {
		info, err := os.Stat(filepath.Join(root, name))
		if err != nil || info.Mode().Perm() != fs.FileMode(0o600) {
			t.Errorf("%s: %v, %v; want mode 0600", name, info, err)
		}
	}
	if auth, err := AuthOf(root, cfg); auth != AuthStored || err != nil {
		t.Errorf("AuthOf = %q, %v", auth, err)
	}
}

func TestLoginRefused(t *testing.T) {
	root := isolatedConfigRoot(t)
	open := testmcp.Start(testmcp.Options{})
	defer open.Close()
	oauth := testmcp.NewOAuth()
	oauth.WithoutPKCE()
	noPKCE := testmcp.Start(testmcp.Options{Authorize: oauth.Valid, Extra: oauth})
	defer noPKCE.Close()
	for _, tc := range []struct {
		name string
		cfg  ServerConfig
		want string
	}{
		{"no authorization", ServerConfig{Name: "s", URL: open.URL}, "nothing to log in to"},
		{"no PKCE", ServerConfig{Name: "s", URL: noPKCE.URL}, "PKCE"},
		{"stdio", ServerConfig{Name: "s", Command: "x"}, "stdio server"},
		{"configured header", ServerConfig{Name: "s", URL: noPKCE.URL, Headers: map[string]string{"authorization": "x"}}, "Authorization header"},
	} {
		err := Login(t.Context(), root, tc.cfg, LoginOptions{Out: io.Discard})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: Login = %v, want an error with %q", tc.name, err, tc.want)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "mcp-auth.json")); !os.IsNotExist(err) {
		t.Errorf("a refused login left a credential file: %v", err)
	}
}
