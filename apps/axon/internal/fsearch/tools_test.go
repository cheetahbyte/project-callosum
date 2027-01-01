package fsearch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/mcp"
	"github.com/cheetahbyte/axon/internal/tools"
)

func searchTools(t *testing.T, multi bool) map[string]searchTool {
	t.Helper()
	c := &Client{tools: []mcp.ToolInfo{{
		Name:        "grep",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"},"regex":{"type":"boolean"}},"required":["query"]}`),
	}}}
	if multi {
		c.tools = append(c.tools, mcp.ToolInfo{
			Name:        "multi_grep",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"patterns":{"type":"array","items":{"type":"string"}},"constraints":{"type":"string"}},"required":["patterns"]}`),
		})
	}
	out := map[string]searchTool{}
	for _, tool := range c.Tools() {
		out[tool.Spec().Name] = tool.(searchTool)
	}
	return out
}

func TestGrepSchemaAcceptsEitherSearchMode(t *testing.T) {
	t.Parallel()
	schema := searchTools(t, true)["grep"].Spec().Schema
	for _, args := range []string{`{"query":"foo","regex":true}`, `{"patterns":["foo","bar"],"constraints":"*.go"}`} {
		if _, err := tools.Validate(schema, json.RawMessage(args)); err != nil {
			t.Errorf("validating %s: %v", args, err)
		}
	}
	if _, err := tools.Validate(schema, json.RawMessage(`{"patterns":[{}]}`)); err == nil {
		t.Error("schema accepted an object as a literal pattern")
	}
	if _, err := tools.Validate(schema, json.RawMessage(`{"patterns":["foo"],"constraints":{}}`)); err == nil {
		t.Error("schema accepted an object as file constraints")
	}
}

func TestGrepSchemaStillRequiresQueryWithoutMultiGrep(t *testing.T) {
	t.Parallel()
	schema := searchTools(t, false)["grep"].Spec().Schema
	if _, err := tools.Validate(schema, json.RawMessage(`{"patterns":["foo"]}`)); err == nil {
		t.Error("grep without multi_grep accepted a call without query")
	}
}

func TestGrepPatternsSendTheSameRequestAsMultiGrep(t *testing.T) {
	t.Parallel()
	registered := searchTools(t, true)
	direct, ok := registered["multi_grep"]
	if !ok {
		t.Fatal("multi_grep is no longer registered")
	}
	cwd := realTemp(t)
	raw := json.RawMessage(`{"patterns":["[a-z]","foo|bar"],"constraints":"*.go !test/","path":"src","cursor":"073","maxResults":10,"context":2,"output_mode":"files_with_matches"}`)
	remote, body, err := registered["grep"].request(cwd, raw)
	if err != nil {
		t.Fatal(err)
	}
	directRemote, directBody, err := direct.request(cwd, raw)
	if err != nil {
		t.Fatal(err)
	}
	if remote != "multi_grep" || remote != directRemote || string(body) != string(directBody) {
		t.Fatalf("grep sent %s %s, direct multi_grep sent %s %s", remote, body, directRemote, directBody)
	}
	var want, got map[string]json.RawMessage
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	want["path"], _ = json.Marshal(filepath.Join(cwd, "src"))
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("backend request changed search arguments: got %s", body)
	}
}

func TestGrepQueryStillUsesGrepBackend(t *testing.T) {
	t.Parallel()
	grep := searchTools(t, true)["grep"]
	raw := json.RawMessage(`{"cursor":"2","path":"/","query":"*.go a|b","regex":true}`)
	remote, body, err := grep.request("/project", raw)
	if err != nil || remote != "grep" || string(body) != string(raw) {
		t.Errorf("got %s %s (%v); want grep %s", remote, body, err, raw)
	}
}

func TestGrepFoldsConstraintsIntoQuery(t *testing.T) {
	t.Parallel()
	grep := searchTools(t, true)["grep"]
	remote, body, err := grep.request("/project", json.RawMessage(`{"path":"/","query":"foo","constraints":"*.go"}`))
	want := `{"path":"/","query":"*.go foo"}`
	if err != nil || remote != "grep" || string(body) != want {
		t.Errorf("got %s %s (%v); want grep %s", remote, body, err, want)
	}
}

func TestGrepRejectsMixedSearchModes(t *testing.T) {
	t.Parallel()
	grep := searchTools(t, true)["grep"]
	for _, tc := range []struct{ args, want string }{
		{`{"query":"foo","patterns":["bar"]}`, "not both"},
		{`{"constraints":"*.go"}`, "next to query"},
		{`{"query":"foo","constraints":""}`, "next to query"},
	} {
		_, _, err := grep.request("/project", json.RawMessage(tc.args))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: wanted error containing %q, got %v", tc.args, tc.want, err)
		}
	}
}

func TestGuidanceRecommendsGrepForLiteralAlternatives(t *testing.T) {
	t.Parallel()
	c := &Client{
		tools: []mcp.ToolInfo{{Name: "multi_grep"}},
		guide: "- find_files: file names.\n- multi_grep: several spellings.",
	}
	got := c.Guidance()
	if strings.Contains(got, "multi_grep") || !strings.Contains(got, "grep with patterns") || !strings.Contains(got, "constraints") {
		t.Errorf("guidance should recommend grep with patterns and constraints: %q", got)
	}
}

func TestFindSkipsNestedCheckoutsUnlessExplicit(t *testing.T) {
	t.Parallel()
	cwd := realTemp(t)
	for _, dir := range []string{"worktrees", "codex"} {
		if err := os.MkdirAll(filepath.Join(cwd, ".claude", dir), 0750); err != nil {
			t.Fatal(err)
		}
	}
	find := searchTool{remote: "find_files"}
	for _, tc := range []struct{ query, path, want string }{
		{"login", "", "!.claude/worktrees/ !.claude/codex/ login"},
		{".claude/ login", "", ".claude/ login"},
		{"login", ".claude/worktrees", "login"},
		{"login", "/", "login"},
		{"", "", ""},
	} {
		raw, _ := json.Marshal(map[string]string{"query": tc.query, "path": tc.path})
		_, body, err := find.request(cwd, raw)
		var got struct{ Query string }
		if err != nil || json.Unmarshal(body, &got) != nil || got.Query != tc.want {
			t.Errorf("%s: got %s (%v), want %q", raw, body, err, tc.want)
		}
	}
}

func TestGoFunctionSearchTargetsDeclarations(t *testing.T) {
	t.Parallel()
	grep := searchTools(t, true)["grep"]
	raw := json.RawMessage(`{"query":"Run","go_function":true,"path":"src","maxResults":3}`)
	if _, err := tools.Validate(grep.Spec().Schema, raw); err != nil {
		t.Fatal(err)
	}
	remote, body, err := grep.request("/project", raw)
	var got struct {
		Query, Path string
		Regex       bool
		MaxResults  int
	}
	if err != nil || remote != "grep" || json.Unmarshal(body, &got) != nil || !got.Regex || got.Path != "/project/src" || got.MaxResults != 3 || !strings.HasPrefix(got.Query, "*.go ") || strings.Contains(string(body), "go_function") {
		t.Fatalf("got %s %s (%v)", remote, body, err)
	}
	re := regexp.MustCompile(strings.TrimPrefix(got.Query, "*.go "))
	for line, want := range map[string]bool{"func Run() {": true, "func (c *Client) Run() {": true, "func Run[T any]() {": true, "c.Run()": false, "func Runner()": false, "// func Run()": false} {
		if re.MatchString(line) != want {
			t.Errorf("unexpected match for %q", line)
		}
	}
}

func TestGoFunctionSearchRejectsAmbiguousInput(t *testing.T) {
	t.Parallel()
	grep := searchTools(t, true)["grep"]
	for _, raw := range []string{`{"go_function":true,"query":"a|b"}`, `{"go_function":true,"patterns":["Run"]}`, `{"go_function":true,"query":"Run","regex":true}`} {
		if _, _, err := grep.request("/project", json.RawMessage(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}
