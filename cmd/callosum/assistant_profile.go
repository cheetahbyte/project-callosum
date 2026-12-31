package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func assistantProfileCommand(id string, set bool, in io.Reader, out, errOut io.Writer) int {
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
	profile, err := rt.ReadAssistantProfile(ctx, id)
	if err != nil {
		return assistantProfileError(err, errOut)
	}
	return writeJSON(profile, out, errOut)
}

func readAssistantProfile(in io.Reader) (runtime.AssistantProfile, error) {
	var input struct {
		Instructions *string  `json:"instructions"`
		Skills       []string `json:"skills"`
		Revision     string   `json:"revision"`
	}
	dec := json.NewDecoder(in)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil || input.Instructions == nil {
		return runtime.AssistantProfile{}, &inference.InputError{Field: "stdin", Message: "expected a JSON object with instructions (string) and optionally the loaded revision"}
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
