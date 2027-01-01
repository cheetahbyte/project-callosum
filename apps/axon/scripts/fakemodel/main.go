// Command fakemodel serves scripted replies on localhost: one reply text for
// the budget script, or with -steps a JSON array of testmodel.Step for
// manual checks, or an object {"main": [...], "lanes": [{"firstUser": …,
// "instructions": …, "steps": [...]}]} served with testmodel.StartLanes.
// With -root, tool call arguments may name $CHILD (the newest subagent
// session under that config root), $QUESTION (the newest question id), and
// $HANDLE (the first handle of the newest collapse in a top-level session).
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"

	testmodel "github.com/cheetahbyte/soma/pkg/somatest/model"
)

type laneFile struct {
	Main  []testmodel.Step `json:"main"`
	Lanes []testmodel.Lane `json:"lanes"`
}

func main() {
	stepsFile := flag.String("steps", "", "a JSON array of testmodel.Step served in order, or an object with main steps and lanes")
	root := flag.String("root", "", "config root whose sessions $CHILD and $QUESTION are read from")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: fakemodel <reply text>")
		fmt.Fprintln(os.Stderr, "       fakemodel [-root <config root>] -steps <file>")
	}
	flag.Parse()
	var script laneFile
	switch {
	case *stepsFile == "" && flag.NArg() == 1:
		script.Main = []testmodel.Step{{Text: flag.Arg(0)}}
	case *stepsFile != "" && flag.NArg() == 0:
		data, err := os.ReadFile(*stepsFile)
		if err == nil {
			if t := bytes.TrimSpace(data); len(t) > 0 && t[0] == '{' {
				err = json.Unmarshal(data, &script)
			} else {
				err = json.Unmarshal(data, &script.Main)
			}
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "fakemodel:", err)
			os.Exit(1)
		}
	default:
		flag.Usage()
		os.Exit(2)
	}
	srv := testmodel.StartLanes(script.Main, script.Lanes...)
	defer srv.Close()
	if *root != "" {
		srv.SetExpand(func(args string) string { return expand(*root, args) })
	}
	fmt.Println(srv.URL)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
}

var (
	questionID = regexp.MustCompile(`Question ID: ([0-9a-f-]+)`)
	handle     = regexp.MustCompile(`"kind":"collapse".*?"handles":\["([0-9a-f]+)"`)
)

// expand replaces $CHILD, $QUESTION, and $HANDLE with ids read from the
// session files under root at the time the step is served.
func expand(root, args string) string { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	if !strings.Contains(args, "$") {
		return args
	}
	files, _ := filepath.Glob(filepath.Join(root, "sessions", "*", "*.jsonl"))
	sort.Slice(files, func(i, j int) bool { return filepath.Base(files[i]) < filepath.Base(files[j]) })
	child, question, collapsed := "missing", "missing", "missing"
	for _, path := range files {
		f, err := os.Open(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(nil, 1<<26)
		var head struct {
			ID     string `json:"id"`
			Parent string `json:"parent"`
		}
		if sc.Scan() {
			_ = json.Unmarshal(sc.Bytes(), &head)
		}
		if head.Parent != "" {
			child = head.ID
		} else {
			for sc.Scan() {
				if m := questionID.FindSubmatch(sc.Bytes()); m != nil && bytes.Contains(sc.Bytes(), []byte(`"kind":"injected"`)) {
					question = string(m[1])
				}
				if m := handle.FindSubmatch(sc.Bytes()); m != nil {
					collapsed = string(m[1])
				}
			}
		}
		_ = f.Close()
	}
	return strings.NewReplacer("$CHILD", child, "$QUESTION", question, "$HANDLE", collapsed).Replace(args)
}
