package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func assistantProfileCommand(args []string, in io.Reader, out, errOut io.Writer) int {
	const usage = "Usage: callosum assistant profile ID [--set]"
	invalidUsage := func() int {
		_, _ = fmt.Fprintln(errOut, usage)
		return 2
	}
	if len(args) == 0 {
		return invalidUsage()
	}
	id := args[0]
	if len(args) == 1 && (id == "--help" || id == "-h") {
		return printText(out, usage)
	}
	set := len(args) == 2 && args[1] == "--set"
	if len(args) != 1 && !set || strings.TrimSpace(id) == "" || strings.HasPrefix(id, "-") {
		return invalidUsage()
	}
	var replacement runtime.AssistantProfile
	if set {
		var err error
		replacement, err = readAssistantProfile(in)
		if err != nil {
			return assistantProfileError(err, errOut)
		}
	}

	rt := hostRuntime()
	ctx, cancel := context.WithTimeout(context.Background(), inspectTimeout)
	defer cancel()
	if set {
		if err := rt.SetAssistantProfile(ctx, id, replacement); err != nil {
			return assistantProfileError(err, errOut)
		}
	}
	profile, err := rt.AssistantProfile(ctx, id)
	if err != nil {
		return assistantProfileError(err, errOut)
	}
	if profile.Skills == nil {
		profile.Skills = []string{}
	}
	available := []string{}
	skills, _ := rt.Skills()
	for _, s := range skills {
		if s.Source == "user" && s.Unusable == "" {
			available = append(available, s.Name)
		}
	}
	if err := json.NewEncoder(out).Encode(struct {
		runtime.AssistantProfile
		Available []string `json:"available"`
	}{profile, available}); err != nil {
		return 1
	}
	return 0
}

func readAssistantProfile(in io.Reader) (runtime.AssistantProfile, error) {
	var input struct {
		Instructions *string  `json:"instructions"`
		Skills       []string `json:"skills"`
		Revision     string   `json:"revision"`
	}
	dec := json.NewDecoder(in)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil || input.Instructions == nil || input.Skills == nil {
		return runtime.AssistantProfile{}, &inference.InputError{Field: "stdin", Message: "expected a JSON object with instructions (string), skills (array of names) and optionally the loaded revision"}
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return runtime.AssistantProfile{}, &inference.InputError{Field: "stdin", Message: "expected exactly one JSON object"}
	}
	return runtime.AssistantProfile{Instructions: *input.Instructions, Skills: input.Skills, Revision: input.Revision}, nil
}

func assistantProfileError(err error, errOut io.Writer) int {
	_, _ = fmt.Fprintln(errOut, "callosum:", errText(err))
	if _, ok := errors.AsType[*inference.InputError](err); ok {
		return 2
	}
	return 1
}
