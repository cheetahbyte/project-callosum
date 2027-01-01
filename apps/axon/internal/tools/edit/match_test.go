package edit

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestAppliesSeveralEdits(t *testing.T) {
	content := "alpha\nbeta\ngamma\ndelta\n"
	got, err := Apply(content, []Edit{
		{OldText: "beta", NewText: "BETA"},
		{OldText: "delta", NewText: "beta"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := "alpha\nBETA\ngamma\nbeta\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestAmbiguousEditReportsSourceLines(t *testing.T) {
	for _, tc := range []struct{ content, old, want string }{
		{"x := 1\ny := 2\nx := 1\n", "x := 1", "2 occurrences of edits[0] in the file at lines 1, 3."},
		{"header   \r\n“hi”\r\n\r\n“hi”", `"hi"`, "at lines 2, 4."},
		{strings.Repeat("x\n", 20), "x", "20 occurrences of edits[0] in the file at lines 1, 2, 3, 4, 5, and 15 more."},
	} {
		_, err := Apply(tc.content, []Edit{{OldText: tc.old, NewText: "replacement"}})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("got %v, want error containing %q", err, tc.want)
		}
	}
}

func TestAmbiguousFoldedMultilineEditShowsSourceEdges(t *testing.T) {
	const block = "“start”\r\ninterior\r\nend\r\n"
	content := bom + "before one\r\n" + block + "after one\r\nnot nearby\r\nbefore two\r\n" + block + "after two"
	_, err := Apply(content, []Edit{{OldText: "\"start\"\ninterior\nend\n", NewText: "replacement"}})
	if err == nil {
		t.Fatal("expected ambiguity")
	}
	msg := err.Error()
	for _, want := range []string{"at lines 2, 8.", "1: before one\n2: “start”\n...\n4: end\n5: after one", "7: before two\n8: “start”\n...\n10: end\n11: after two"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q missing %q", msg, want)
		}
	}
	if strings.Contains(msg, "interior") || strings.Contains(msg, "not nearby") {
		t.Fatalf("error included omitted source: %q", msg)
	}
}

func TestAmbiguousEditContextIsBoundedAcrossBatch(t *testing.T) {
	long := strings.Repeat("€", 20000)
	content := strings.Repeat("omitted-prefix"+long+"call()"+long+"\nlong-neighbor"+long+"\nunrelated\nprior\n", 8)
	edits := make([]Edit, 20)
	var baseline strings.Builder
	for i := range edits {
		edits[i] = Edit{OldText: "call()", NewText: "replacement"}
		if i > 0 {
			baseline.WriteString("\n\n")
		}
		fmt.Fprintf(&baseline, "found 8 occurrences of edits[%d] in the file at lines 1, 5, 9, 13, 17, and 3 more. Include surrounding text to make oldText unique", i)
	}
	_, err := Apply(content, edits)
	if err == nil {
		t.Fatal("expected ambiguity")
	}
	msg := err.Error()
	if len(msg) > baseline.Len()+2048 || !utf8.ValidString(msg) {
		t.Fatalf("error exceeded context budget or was invalid UTF-8 (%d bytes)", len(msg))
	}
	for _, want := range []string{"1: ...", "call()", "2: [long context line omitted]", "9: ...", "found 8 occurrences of edits[19] in the file at lines 1, 5, 9, 13, 17, and 3 more."} {
		if !strings.Contains(msg, want) {
			t.Errorf("error missing %q", want)
		}
	}
	for _, unwanted := range []string{"13: ...", "omitted-prefix", "long-neighbor", "unrelated"} {
		if strings.Contains(msg, unwanted) {
			t.Errorf("error included omitted source %q", unwanted)
		}
	}
}

func TestRejectsSelfOverlappingOccurrences(t *testing.T) {
	_, err := Apply("aaa\n", []Edit{{OldText: "aa", NewText: "b"}})
	if err == nil || !strings.Contains(err.Error(), "edits[0]") {
		t.Fatalf("got %v, want an ambiguity error for edits[0]", err)
	}
}

func TestRejectsOverlappingEdits(t *testing.T) {
	content := "one two three four\n"
	_, err := Apply(content, []Edit{
		{OldText: "four", NewText: "4"},
		{OldText: "one two", NewText: "1 2"},
		{OldText: "two three", NewText: "2 3"},
	})
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "edits[1]") || !strings.Contains(err.Error(), "edits[2]") {
		t.Fatalf("error %q does not name edits[1] and edits[2]", err)
	}
}

func TestRejectsMissingText(t *testing.T) {
	_, err := Apply("hello\n", []Edit{{OldText: "goodbye", NewText: "x"}})
	if err == nil || !strings.Contains(err.Error(), "edits[0]") {
		t.Fatalf("got %v, want an error naming edits[0]", err)
	}
	_, err = Apply("hello\n", []Edit{{OldText: "hello", NewText: "hi"}, {OldText: "absent", NewText: "x"}})
	if err == nil || !strings.Contains(err.Error(), "edits[1]") {
		t.Fatalf("got %v, want an error naming edits[1]", err)
	}
}

func TestMissingTextIncludesClosestMatchAndAllFailures(t *testing.T) {
	content := "func main() {\n\tfmt.Println(\"hi\")\n\treturn\n}\n"
	_, err := Apply(content, []Edit{
		{OldText: "  fmt.Println(\"hi\")\n  return", NewText: "x"},
		{OldText: "totally absent", NewText: "y"},
	})
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	for _, want := range []string{"edits[0]", "edits[1]", "indentation/whitespace", "2: \tfmt.Println(\"hi\")"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q missing %q", msg, want)
		}
	}
}

func TestRejectsEmptyOldText(t *testing.T) {
	_, err := Apply("hello\n", []Edit{{OldText: "hello", NewText: "hi"}, {OldText: "", NewText: "x"}})
	if err == nil || !strings.Contains(err.Error(), "edits[1]") || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("got %v, want an empty-oldText error naming edits[1]", err)
	}
	if _, err := Apply("hello\n", nil); err == nil {
		t.Fatal("expected an error for no edits")
	}
}

func TestFuzzyTrailingWhitespace(t *testing.T) {
	content := "keep  \nfunc f() {   \n\treturn 1  \n}\ntail \t\n"
	got, err := Apply(content, []Edit{{OldText: "func f() {\n\treturn 1\n}", NewText: "func f() {\n\treturn 2\n}"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := "keep  \nfunc f() {\n\treturn 2\n}\ntail \t\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestFuzzyQuotesAndDashes(t *testing.T) {
	content := "say \u201chello\u201d \u2013 it\u2019s fine\nother \u201cline\u201d\n"
	got, err := Apply(content, []Edit{{OldText: `say "hello" - it's fine`, NewText: `say "bye"`}})
	if err != nil {
		t.Fatal(err)
	}
	if want := "say \"bye\"\nother \u201cline\u201d\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestFuzzyUnicodeNormalization(t *testing.T) {
	content := "caf\u00e9 au lait\u2026\nfull\uff1dwidth\n"
	got, err := Apply(content, []Edit{
		{OldText: "cafe\u0301 au lait...", NewText: "tea"},
		{OldText: "full=width", NewText: "narrow"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := "tea\nnarrow\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestFuzzyAmbiguityIsRejected(t *testing.T) {
	content := "it\u2019s\nit\u2018s\n"
	_, err := Apply(content, []Edit{{OldText: "it's", NewText: "x"}})
	if err == nil || !strings.Contains(err.Error(), "edits[0]") || !strings.Contains(err.Error(), "2") {
		t.Fatalf("got %v, want an ambiguity error for edits[0] with count 2", err)
	}
}

func TestFuzzyMatchMustNotSplitACharacter(t *testing.T) {
	_, err := Apply("wait\u2026\n", []Edit{{OldText: "wait..", NewText: "x"}})
	if err == nil {
		t.Fatal("a match ending inside the expansion of \u2026 must not apply")
	}
}

func TestPreservesCRLF(t *testing.T) {
	content := "one\r\ntwo\r\nthree\r\n"
	got, err := Apply(content, []Edit{{OldText: "two\nthree", NewText: "2\n3\n3b"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := "one\r\n2\r\n3\r\n3b\r\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestPreservesBOM(t *testing.T) {
	got, err := Apply("\ufeffa\nb\n", []Edit{{OldText: "a", NewText: "c"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := "\ufeffc\nb\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestExactMatchWinsOverFuzzy(t *testing.T) {
	content := "x = \"a\"\ny = \u201ca\u201d\n"
	got, err := Apply(content, []Edit{{OldText: `"a"`, NewText: `"b"`}})
	if err != nil {
		t.Fatal(err)
	}
	if want := "x = \"b\"\ny = \u201ca\u201d\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestExactAndFuzzyEditsTogether(t *testing.T) {
	content := "a \u201cq\u201d  \nb = 1\n"
	got, err := Apply(content, []Edit{
		{OldText: "b = 1", NewText: "b = 2"},
		{OldText: `a "q"`, NewText: `a "r"`},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := "a \"r\"  \nb = 2\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRejectsNoChange(t *testing.T) {
	if _, err := Apply("same\n", []Edit{{OldText: "same", NewText: "same"}}); err == nil {
		t.Fatal("expected an error when nothing changes")
	}
}
