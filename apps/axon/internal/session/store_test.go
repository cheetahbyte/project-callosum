package session

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNormalizeStoreValue(t *testing.T) {
	for _, c := range []struct {
		in, want string
		chars    int
	}{
		{`{"a": 1, "b": [1, 2]}`, `{"a":1,"b":[1,2]}`, 17},
		{` "x" `, `"x"`, 3},
		{`"<>&"`, "\"\x5cu003c\x5cu003e\x5cu0026\"", 20},
		{"\"\xe2\x80\xa8\xe2\x80\xa9\"", "\"\x5cu2028\x5cu2029\"", 14},
		{`"é"`, `"é"`, 3},
		{"\"\x5cu00e9\"", "\"\x5cu00e9\"", 8},
		{`"a\"b\\c"`, `"a\"b\\c"`, 9},
		{`"🙂"`, `"🙂"`, 3},
	} {
		got, chars, err := NormalizeStoreValue(json.RawMessage(c.in))
		if err != nil || string(got) != c.want || chars != c.chars {
			t.Errorf("NormalizeStoreValue(%s) = %s, %d, %v; want %s, %d", c.in, got, chars, err, c.want, c.chars)
			continue
		}
		again, n, _ := NormalizeStoreValue(got)
		if string(again) != string(got) || n != chars {
			t.Errorf("normalizing %s again gave %s, %d", got, again, n)
		}
		line, err := json.Marshal(Entry{Kind: KindStore, Key: "k", Value: json.RawMessage(c.in)})
		if err != nil || !strings.Contains(string(line), `"value":`+c.want+`}`) {
			t.Errorf("entry line %s, %v does not hold %s", line, err, c.want)
		}
	}
	if _, _, err := NormalizeStoreValue(json.RawMessage(`{"a":`)); err == nil {
		t.Error("NormalizeStoreValue accepted invalid JSON")
	}
}

func TestNormalizeStoreValuesLimits(t *testing.T) {
	str := func(n int, s string) json.RawMessage {
		v, _ := json.Marshal(strings.Repeat(s, n))
		return v
	}
	if _, chars, err := normalizeStoreValues(map[string]json.RawMessage{"k": str(MaxStoreValueChars-2, "é")}); err != nil || chars["k"] != MaxStoreValueChars {
		t.Errorf("a value of exactly the limit: %v, %v", chars, err)
	}
	for name, values := range map[string]map[string]json.RawMessage{
		"one over the limit":         {"k": str(MaxStoreValueChars-1, "x")},
		"escapes over the limit":     {"k": str(MaxStoreValueChars/6+1, "<")},
		"an empty key":               {"": json.RawMessage(`1`)},
		"a value that is not JSON":   {"k": json.RawMessage(`[1,`)},
		"one bad value among others": {"a": json.RawMessage(`1`), "b": str(MaxStoreValueChars, "x")},
	} {
		if _, _, err := normalizeStoreValues(values); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestStoreTotalAfter(t *testing.T) {
	stored := map[string]json.RawMessage{"a": json.RawMessage(`"éé"`), "b": json.RawMessage(`1`)}
	for _, c := range []struct {
		total int
		chars map[string]int
		want  int
	}{
		{5, map[string]int{"c": 10}, 15},
		{5, map[string]int{"a": 1}, 2},
		{5, map[string]int{"a": 4, "b": 3, "c": 2}, 9},
		{MaxStoreTotalChars + 4, map[string]int{"a": 1}, MaxStoreTotalChars + 1},
	} {
		if got := storeTotalAfter(stored, c.total, c.chars); got != c.want {
			t.Errorf("storeTotalAfter(%d, %v) = %d, want %d", c.total, c.chars, got, c.want)
		}
	}
}
