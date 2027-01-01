package codemode

import (
	"regexp"

	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"
)

// reModule exposes Go's stdlib regexp to Starlark scripts so models can filter
// large tool outputs without awkward string slicing.
var reModule = &starlarkstruct.Module{
	Name: "re",
	Members: starlark.StringDict{
		"search":  starlark.NewBuiltin("re.search", reSearch),
		"findall": starlark.NewBuiltin("re.findall", reFindAll),
		"sub":     starlark.NewBuiltin("re.sub", reSub),
		"split":   starlark.NewBuiltin("re.split", reSplit),
	},
}

func reSearch(_ *starlark.Thread, fn *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var pattern, text string
	if err := starlark.UnpackPositionalArgs(fn.Name(), args, kwargs, 2, &pattern, &text); err != nil {
		return nil, err
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	m := re.FindStringSubmatch(text)
	if m == nil {
		return starlark.None, nil
	}
	elems := make([]starlark.Value, len(m))
	for i, s := range m {
		elems[i] = starlark.String(s)
	}
	return starlark.NewList(elems), nil
}

func reFindAll(_ *starlark.Thread, fn *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var pattern, text string
	n := -1
	if err := starlark.UnpackArgs(fn.Name(), args, kwargs, "pattern", &pattern, "text", &text, "n?", &n); err != nil {
		return nil, err
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	matches := re.FindAllString(text, n)
	elems := make([]starlark.Value, len(matches))
	for i, s := range matches {
		elems[i] = starlark.String(s)
	}
	return starlark.NewList(elems), nil
}

func reSub(_ *starlark.Thread, fn *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var pattern, repl, text string
	if err := starlark.UnpackPositionalArgs(fn.Name(), args, kwargs, 3, &pattern, &repl, &text); err != nil {
		return nil, err
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	return starlark.String(re.ReplaceAllString(text, repl)), nil
}

func reSplit(_ *starlark.Thread, fn *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var pattern, text string
	n := -1
	if err := starlark.UnpackArgs(fn.Name(), args, kwargs, "pattern", &pattern, "text", &text, "n?", &n); err != nil {
		return nil, err
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	parts := re.Split(text, n)
	elems := make([]starlark.Value, len(parts))
	for i, s := range parts {
		elems[i] = starlark.String(s)
	}
	return starlark.NewList(elems), nil
}
