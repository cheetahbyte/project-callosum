package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func (w *window) typeServer(name, command string) {
	w.t.Helper()
	w.field("Server name", name)
	w.field("Server command", command)
}

func (w *window) field(label, text string) {
	w.t.Helper()
	w.click(label)
	w.Key(ui.Cmd, ui.KeyA)
	w.Key(0, ui.KeyBackspace)
	w.Type(text)
}

func (w *window) variables(pairs ...string) {
	w.t.Helper()
	w.rows("Add variable", "Variable value", pairs...)
}

// rows adds name and value rows; a new row takes the focus in its name.
func (w *window) rows(add, value string, pairs ...string) {
	w.t.Helper()
	for i := 0; i < len(pairs); i += 2 {
		w.click(add)
		w.Frame()
		w.Type(pairs[i])
		w.Key(0, ui.KeyTab)
		if !w.Focused(value) {
			w.t.Fatalf("Tab did not reach %s", value)
		}
		w.Type(pairs[i+1]) //nolint:gosec // G602: callers pass pairs
	}
}

func (w *window) argument(text string) {
	w.t.Helper()
	w.click("Add argument")
	w.Frame()
	if !w.Focused("Argument") && !w.anyFocused("Argument") {
		w.t.Fatal("the new row does not have the focus")
	}
	w.Type(text)
}

func (w *window) anyFocused(label string) bool {
	for _, info := range w.AccessAll() {
		if info.Name == label && info.Focused {
			return true
		}
	}
	return false
}

func (w *window) addDisabled() bool {
	w.t.Helper()
	disabled := false
	for _, info := range w.AccessAll() {
		if info.Name == "Add server" {
			disabled = info.Disabled
		}
	}
	return disabled
}

func definitionCopies(t *testing.T, back *backend) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(back.dataDir, "integrations", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func storedDefinition(t *testing.T, back *backend) map[string]any {
	t.Helper()
	files := definitionCopies(t, back)
	if len(files) != 1 {
		t.Fatalf("stored %v", files)
	}
	info, err := os.Stat(files[0])
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("copy: %v %v", info, err)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err = json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAddServerFormOnThisMacSubmitsOnlyTheSelectedKind(t *testing.T) {
	f := newFixture(t)
	f.assistant()
	w := f.open()
	w.settings("MCP servers")
	w.shows("No servers yet")
	w.click("Add server")
	w.until("focus in the name", func() bool { return w.Focused("Server name") })
	w.shows("Only add programs you trust.")
	if w.HasText("Runs on") || !w.addDisabled() || !w.Checked("Command") {
		t.Fatalf("empty dialog: %q", w.Texts())
	}
	w.click("Command")
	w.Key(0, ui.KeyRight)
	w.until("the arrow to choose URL", func() bool { return w.Checked("URL") })
	w.Key(0, ui.KeyLeft)
	w.until("the arrow to choose Command", func() bool { return w.Checked("Command") })
	w.typeServer("  notes  ", "  uvx  ")
	w.argument(" two words ")
	w.click("Add argument")
	w.argument("")
	w.argument("--flag")
	w.variables("TOKEN", " secret-token ")
	w.click("URL")
	if !w.Checked("URL") || !w.addDisabled() || w.HasText("Only add programs you trust.") {
		t.Fatalf("URL without an address: %q", w.Texts())
	}
	w.field("Server URL", "https://mcp.example/mcp")
	w.rows("Add header", "Header value", "X-Key", "header-token")
	w.click("Command")
	w.until("the command tab", func() bool { return w.HasText("Environment variables") })
	if w.HasText("secret-token") || w.HasText("header-token") {
		t.Fatalf("a value is shown: %q", w.Texts())
	}
	w.click("Add server")
	w.shows("More actions for notes on This Mac")
	w.until("the dialog to close", func() bool { return !w.HasText("Arguments") })
	got := storedDefinition(t, f.back)
	want := `{"args":["uvx"," two words ","--flag"],"env":{"TOKEN":" secret-token "},"name":"notes"}`
	raw, _ := json.Marshal(map[string]any{"name": got["name"], "args": got["command"], "env": got["env"]})
	if string(raw) != want || got["url"] != nil || got["headers"] != nil || got["start_timeout_seconds"] != 60.0 {
		t.Fatalf("stored %v", got)
	}
	w.click("Add server")
	w.until("an empty dialog", func() bool { return w.Focused("Server name") && w.addDisabled() })
	if w.HasText("--flag") || w.HasText("TOKEN") {
		t.Fatalf("kept: %q", w.Texts())
	}
}

func TestAddServerErrorsKeepTheDialog(t *testing.T) {
	f := newFixture(t)
	f.assistant()
	register(t, f.back, definition(t, "github", os.Args[0], ""))
	w := f.open()
	w.settings("MCP servers")
	w.shows("github")
	w.click("Add server")
	for _, c := range []struct{ name, command, want string }{
		{"My Server", "uvx", "Use only a–z, 0–9, - and _ in the name."},
		{"-x", "uvx", "Start the name with a letter or a digit."},
		{"notes", "uvx some-server", "Put arguments in their own rows."},
		{"notes", "npx -y @scope/server", "Put arguments in their own rows."},
		{"notes", "./server", "Enter a program name or a full path."},
		{"notes", "bin/server", "Enter a program name or a full path."},
		{"github", "uvx", "A server named github already exists on This Mac."},
	} {
		w.typeServer(c.name, c.command)
		w.click("Add server")
		w.shows(c.want)
		if !w.HasText("Arguments") {
			t.Fatal("the dialog closed")
		}
	}
	w.click("URL")
	for url, want := range map[string]string{
		"mcp.example":                "Enter a full address starting with https://.",
		"http://mcp.example":         "Use https://. Plain http:// works only for an address on the same machine.",
		"https://a:b@mcp.example":    "Leave the user name and password out of the address.",
		"https://mcp.example/#token": "Remove the part after # from the address.",
	} {
		w.field("Server URL", url)
		w.click("Add server")
		w.shows(want)
	}
	w.field("Server name", "linear")
	w.field("Server URL", "https://mcp.example")
	w.click("Add header")
	w.Frame()
	w.Key(0, ui.KeyTab)
	w.Type("orphan")
	w.click("Add server")
	w.shows("Give every header a name.")
	w.click("Remove header")
	w.rows("Add header", "Header value", "Host", "x")
	w.click("Add server")
	w.shows("Callosum sets one of these headers itself.")
	if got := registered(t, f.back); !slices.Equal(got, []string{"github"}) || len(definitionCopies(t, f.back)) != 0 {
		t.Fatalf("registered %v, copies %v", got, definitionCopies(t, f.back))
	}
}

func TestAddingAServerSendsItOnlyWhenConfirmed(t *testing.T) {
	f := newFixture(t)
	f.assistant()
	b := f.box()
	w := f.paired(b)
	r := w.relay(b)
	w.settings("MCP servers")
	w.shows("No servers yet")
	w.click("Add server")
	w.shows("Runs on")
	w.typeServer("notes", os.Args[0])
	w.click("Runs on")
	w.click("Run on MiniPC")
	w.shows("Everything here, including any passwords or tokens, is sent to MiniPC.")
	w.click("Cancel")
	if n := r.sent("add-integration"); n != 0 {
		t.Fatalf("sent %d definitions before confirming", n)
	}
	for _, kind := range []string{"Command", "URL"} {
		w.click("Add server")
		w.click("Runs on")
		w.click("Run on MiniPC")
		name := strings.ToLower(kind)
		w.field("Server name", name)
		if kind == "URL" {
			w.click("URL")
			w.shows("is sent to MiniPC.")
			w.field("Server URL", "https://mcp.example/mcp")
		} else {
			w.field("Server command", "my-tool")
		}
		w.click("Add server")
		w.shows("More actions for " + name + " on MiniPC")
		w.until("the dialog to close", func() bool { return !w.HasText("Runs on This Mac") && !w.HasText("Cancel") })
	}
	if n := r.sent("add-integration"); n != 2 || len(registered(t, f.back)) != 0 || len(definitionCopies(t, f.back)) != 0 {
		t.Fatalf("sent %d, this Mac %v", n, registered(t, f.back))
	}
	if got := registered(t, b.back); !slices.Equal(got, []string{"command", "url"}) || len(definitionCopies(t, b.back)) != 2 {
		t.Fatalf("paired host has %v", got)
	}
	w.click("Add server")
	w.click("Runs on")
	w.click("Run on MiniPC")
	w.typeServer("command", os.Args[0])
	w.click("Add server")
	w.shows("A server named command already exists on MiniPC.")
}

func TestAddServerOnAnOlderHost(t *testing.T) {
	f := newFixture(t)
	f.assistant()
	b := f.box()
	w := f.paired(b)
	r := w.relay(b)
	r.old = true
	w.settings("MCP servers")
	w.shows("No servers yet")
	w.click("Add server")
	w.click("Runs on")
	w.click("Run on MiniPC")
	w.typeServer("notes", "my-tool")
	w.click("Add server")
	w.shows("MiniPC needs a newer Callosum version for this server.")
	if r.sent("add-integration") != 0 || len(registered(t, f.back))+len(registered(t, b.back)) != 0 {
		t.Fatal("the definition went somewhere")
	}
	w.typeServer("notes", os.Args[0])
	w.click("Add server")
	w.shows("More actions for notes on MiniPC")
}

func TestTestingAURLServer(t *testing.T) {
	f := newFixture(t)
	f.assistant()
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, _ *http.Request) { out.WriteHeader(http.StatusUnauthorized) }))
	t.Cleanup(server.Close)
	w := f.open()
	w.settings("MCP servers")
	w.click("Add server")
	w.field("Server name", "linear")
	w.click("URL")
	w.field("Server URL", server.URL)
	w.click("Add server")
	w.shows("More actions for linear on This Mac")
	w.click("More actions for linear on This Mac")
	w.click("Test")
	w.shows("It needs a sign-in or a valid token.")
	if w.HasText(server.URL) {
		t.Fatal("the address is shown")
	}
}
