package codemode_test

import "testing"

func TestParallelReturnsResultsAndFailuresInInputOrder(t *testing.T) {
	h := &host{results: map[string]string{`read {"path":"a"}`: `{"content":"first"}`, `read {"path":"c"}`: `42`}, failed: map[string]string{`read {"path":"b"}`: "missing"}}
	res, err := run(t, h, `
results = parallel([
    {"tool": "read", "args": {"path": "a"}},
    {"tool": "read", "args": {"path": "b"}},
    {"tool": "read", "args": {"path": "c"}},
])
print(results[0]["content"], results[1]["error"], results[2])
`)
	if err != nil || res.Output != "first missing 42\n" {
		t.Fatalf("result = %+v, %v", res, err)
	}
}

func TestParallelSpansMultipleTransportWindows(t *testing.T) {
	h := &host{}
	res, err := run(t, h, `print(len(parallel([{"tool":"read", "args":{"path":"a"}} for i in range(75)])))`)
	if err != nil || res.Output != "75\n" || len(h.calls) != 75 {
		t.Fatalf("result = %+v, %v; calls = %d", res, err, len(h.calls))
	}
}
