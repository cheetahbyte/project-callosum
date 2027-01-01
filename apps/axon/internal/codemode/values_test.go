package codemode

import (
	"strings"
	"testing"

	"go.starlark.net/starlark"
)

func TestErrorValueEncodesAsObject(t *testing.T) {
	thread := &starlark.Thread{}
	got, err := encodeJSON(thread, &errorValue{msg: `bad "x"`})
	if err != nil || got != `{"error":"bad \"x\""}` {
		t.Errorf("encode = %s, %v", got, err)
	}
	if v, _ := (&errorValue{msg: "m"}).Attr("error"); v != starlark.String("m") {
		t.Errorf("error attribute = %v", v)
	}
	if v, _ := (&errorValue{msg: "m"}).Attr("other"); v != nil {
		t.Errorf("other attribute = %v, want none", v)
	}
}

func dict(pairs ...starlark.Value) *starlark.Dict {
	d := starlark.NewDict(len(pairs) / 2)
	for i := 0; i+1 < len(pairs); i += 2 {
		_ = d.SetKey(pairs[i], pairs[i+1])
	}
	return d
}

func TestNestedCalls(t *testing.T) {
	thread := &starlark.Thread{}
	args := dict(starlark.String("path"), starlark.String("a.txt"))
	ok := starlark.NewList([]starlark.Value{
		dict(starlark.String("tool"), starlark.String("read"), starlark.String("args"), args),
		dict(starlark.String("args"), dict(), starlark.String("tool"), starlark.String("ls")),
	})
	calls, err := nestedCalls(thread, ok)
	if err != nil || len(calls) != 2 || calls[0].Name != "read" || string(calls[0].Args) != `{"path":"a.txt"}` || calls[1].Name != "ls" || string(calls[1].Args) != "{}" {
		t.Fatalf("nestedCalls = %+v, %v", calls, err)
	}
	good := dict(starlark.String("tool"), starlark.String("read"), starlark.String("args"), dict())
	for name, bad := range map[string]starlark.Value{
		"not a dict":    starlark.String("read"),
		"extra key":     dict(starlark.String("tool"), starlark.String("read"), starlark.String("args"), dict(), starlark.String("x"), starlark.None),
		"no args":       dict(starlark.String("tool"), starlark.String("read")),
		"args not dict": dict(starlark.String("tool"), starlark.String("read"), starlark.String("args"), starlark.NewList(nil)),
		"empty tool":    dict(starlark.String("tool"), starlark.String(""), starlark.String("args"), dict()),
		"not JSON":      dict(starlark.String("tool"), starlark.String("read"), starlark.String("args"), dict(starlark.String("f"), starlark.NewBuiltin("f", nil))),
	} {
		if _, err := nestedCalls(thread, starlark.NewList([]starlark.Value{good, bad})); err == nil || !strings.Contains(err.Error(), "call 1") {
			t.Errorf("%s: err = %v, want one naming call 1", name, err)
		}
	}
}

func TestDescribeHints(t *testing.T) {
	for src, want := range map[string]string{
		"x = 1\ntry:\n    x = 2\nexcept:\n    pass": tryHint,
		"import json":              importHint,
		"from x import y":          importHint,
		"async def f():\n    pass": asyncHint,
		"raise 1":                  "fail(message)",
		"class A:\n    pass":       "no classes",
		"def f():\n    global x":   globalHint,
		"return 1":                 returnHint,
		"x = load(\"k\")":          loadHint,
		"load(\"k\")":              loadHint,
		"# try: import json\ns = \"raise class\"": "",
		"s = \"try\" +":                       "",
		"d = {\"await\": 1, \"global\": 2} +": "",
	} {
		_, _, err := starlark.SourceProgramOptions(&fileOptions, scriptFile, src, func(string) bool { return true })
		if err == nil {
			if want != "" {
				t.Errorf("%q compiled, want an error with a hint", src)
			}
			continue
		}
		got := (&run{}).describe(err)
		if want == "" && strings.Contains(got, "Hint:") || want != "" && !strings.Contains(got, want) {
			t.Errorf("%q: %s; want hint %q", src, got, want)
		}
		if !strings.Contains(got, "(line ") {
			t.Errorf("%q: %s names no line", src, got)
		}
	}
}
