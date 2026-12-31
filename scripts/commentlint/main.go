package main

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"log"
	"os"
	"strings"
)

func main() {
	out := json.NewEncoder(os.Stdout)
	for _, path := range os.Args[1:] {
		fs := token.NewFileSet()
		file, err := parser.ParseFile(fs, path, nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			log.Fatal(err)
		}
		if ast.IsGenerated(file) {
			continue
		}
		for _, group := range file.Comments {
			for _, comment := range group.List {
				s := comment.Text
				if strings.HasPrefix(s, "//go:build ") || strings.HasPrefix(s, "//go:embed ") || strings.HasPrefix(s, "//go:generate ") || strings.HasPrefix(s, "//nolint:") || strings.HasPrefix(s, "/*\n#cgo ") {
					continue
				}
				if err := out.Encode([]any{path, fs.PositionFor(comment.Pos(), false).Line, s}); err != nil {
					log.Fatal(err)
				}
			}
		}
	}
}
