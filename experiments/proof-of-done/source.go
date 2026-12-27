package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type function struct {
	name       string // methods as Type.Name
	file, text string
	from, to   int // lines
	brace      int // offset of the byte after the opening brace
	broken     string
	asserts    map[int]bool // lines of its own assertions
	uses       []string
}

type testPackage struct{ funcs map[string]function }

func loadTests(dir string) (testPackage, error) {
	p := testPackage{map[string]function{}}
	files, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	for _, f := range files {
		text, readErr := os.ReadFile(f) //nolint:gosec // G304: a file of the checked-out revision
		if readErr != nil {
			return p, readErr
		}
		fs, parseErr := functionsOf(f, string(text))
		if parseErr != nil {
			return p, parseErr
		}
		for _, fn := range fs {
			p.funcs[fn.name] = fn
		}
	}
	return p, err
}

// helpers returns the test functions that code reaches, in a stable order.
func (p testPackage) helpers(code string, skip ...string) []string {
	seen := map[string]bool{}
	var visit func(uses []string)
	visit = func(uses []string) {
		for _, u := range uses {
			if fn, ok := p.funcs[u]; ok && !seen[u] && !slices.Contains(skip, u) && !strings.HasPrefix(u, "Test") {
				seen[u] = true
				visit(fn.uses)
			}
		}
	}
	if fs, err := functionsOf("x.go", "package x\n"+code); err == nil {
		for _, fn := range fs {
			visit(fn.uses)
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

func functionsOf(path, text string) ([]function, error) {
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, path, text, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var out []function
	for _, d := range file.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		from, to := set.Position(fd.Pos()), set.Position(fd.End())
		fn := function{name: fd.Name.Name, file: filepath.Base(path), text: text[from.Offset:to.Offset] + "\n", from: from.Line, to: to.Line,
			brace: set.Position(fd.Body.Lbrace).Offset + 1, asserts: map[int]bool{}}
		if fd.Recv != nil {
			fn.name = receiver(fd.Recv.List[0].Type) + "." + fn.name
		}
		fn.broken = zeroReturn(set, text, fd.Type.Results)
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.Ident:
				fn.uses = append(fn.uses, n.Name)
			case *ast.CallExpr:
				if asserts(n) {
					fn.asserts[set.Position(n.Pos()).Line] = true
				}
			}
			return true
		})
		out = append(out, fn)
	}
	return out, nil
}

func receiver(e ast.Expr) string {
	if s, ok := e.(*ast.StarExpr); ok {
		e = s.X
	}
	if id, ok := e.(*ast.Ident); ok {
		return id.Name
	}
	return "?"
}

func asserts(c *ast.CallExpr) bool {
	switch f := c.Fun.(type) {
	case *ast.Ident:
		return f.Name == "expect"
	case *ast.SelectorExpr:
		x, ok := f.X.(*ast.Ident)
		return ok && x.Name == "t" && slices.Contains([]string{"Fatal", "Fatalf", "Error", "Errorf"}, f.Sel.Name)
	}
	return false
}

// zeroReturn is code that, placed first in a body, returns zero values. The
// old body stays behind it so that the file still compiles.
func zeroReturn(set *token.FileSet, text string, results *ast.FieldList) string {
	if results == nil || len(results.List) == 0 || len(results.List[0].Names) > 0 {
		return " if true { return }; "
	}
	var decl, names []string
	for i, r := range results.List {
		typ := text[set.Position(r.Type.Pos()).Offset:set.Position(r.Type.End()).Offset]
		decl = append(decl, fmt.Sprintf("var zero%d %s", i, typ))
		names = append(names, fmt.Sprintf("zero%d", i))
	}
	return " if true { " + strings.Join(decl, "; ") + "; return " + strings.Join(names, ", ") + " }; "
}

func breakFunction(text string, fn function) string {
	return text[:fn.brace] + fn.broken + text[fn.brace:]
}

var renames = map[string]string{"rt": "app", "gateway": "provider", "f": "env", "err": "problem", "dir": "folder", "v": "state", "s": "setup"}

const expectSource = `func expect(t *testing.T, ok bool, format string, args ...any) {
	t.Helper()
	if !ok {
		t.Fatalf(format, args...)
	}
}
`

// reword keeps what a test asserts and changes how it reads: another name,
// other variable names, no comments, and a helper instead of if blocks.
func reword(code, name string) (string, error) {
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, "x.go", "package x\n"+code, 0)
	if err != nil {
		return "", err
	}
	fd := file.Decls[0].(*ast.FuncDecl) //nolint:forcetypeassert,errcheck // the input is one function
	fd.Name.Name = name
	taken := map[string]bool{}
	ast.Inspect(fd, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			taken[id.Name] = true
		}
		return true
	})
	ast.Inspect(fd, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Ident:
			if to := renames[n.Name]; to != "" && !taken[to] && n.Obj != nil && n.Obj.Kind == ast.Var {
				n.Name = to
			}
		case *ast.BlockStmt:
			for i, s := range n.List {
				n.List[i] = expectation(s)
			}
		}
		return true
	})
	var b bytes.Buffer
	if err := format.Node(&b, token.NewFileSet(), fd); err != nil {
		return "", err
	}
	return b.String() + "\n", nil
}

func expectation(s ast.Stmt) ast.Stmt {
	cond, ok := s.(*ast.IfStmt)
	if !ok || cond.Else != nil || len(cond.Body.List) != 1 {
		return s
	}
	x, ok := cond.Body.List[0].(*ast.ExprStmt)
	if !ok {
		return s
	}
	call, ok := x.X.(*ast.CallExpr)
	if !ok || !asserts(call) {
		return s
	}
	args := []ast.Expr{ast.NewIdent("t"), &ast.UnaryExpr{Op: token.NOT, X: &ast.ParenExpr{X: cond.Cond}}}
	if !strings.HasSuffix(call.Fun.(*ast.SelectorExpr).Sel.Name, "f") { //nolint:forcetypeassert,errcheck // checked by asserts
		args = append(args, &ast.BasicLit{Kind: token.STRING, Value: `"%v"`})
	}
	check := &ast.ExprStmt{X: &ast.CallExpr{Fun: ast.NewIdent("expect"), Args: append(args, call.Args...)}}
	if cond.Init == nil {
		return check
	}
	return &ast.BlockStmt{List: []ast.Stmt{cond.Init, check}}
}

var importPaths = map[string]string{
	"bytes": "bytes", "context": "context", "errors": "errors", "fmt": "fmt", "maps": "maps", "os": "os", "filepath": "path/filepath",
	"slices": "slices", "strings": "strings", "sync": "sync", "testing": "testing", "time": "time",
	"history":   "github.com/cheetahbyte/project-callosum/internal/history",
	"inference": "github.com/cheetahbyte/project-callosum/internal/inference",
	"jobs":      "github.com/cheetahbyte/project-callosum/internal/jobs",
	"runtime":   "github.com/cheetahbyte/project-callosum/internal/runtime",
	"wire":      "github.com/cheetahbyte/soma/pkg/wire",
}

// variantsFile holds every changed test of one package.
func variantsFile(pkg string, vs []version) (string, error) {
	name := filepath.Base(pkg)
	if pkg != history {
		name += "_test"
	}
	var body strings.Builder
	body.WriteString(expectSource)
	for _, v := range vs {
		i := strings.Index(v.code, "(")
		body.WriteString("\nfunc " + v.runName() + v.code[i:])
	}
	file, err := parser.ParseFile(token.NewFileSet(), "x.go", "package x\n"+body.String(), 0)
	if err != nil {
		return "", err
	}
	used := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		if s, ok := n.(*ast.SelectorExpr); ok {
			if x, ok := s.X.(*ast.Ident); ok && x.Obj == nil && importPaths[x.Name] != "" {
				used[x.Name] = true
			}
		}
		return true
	})
	var out strings.Builder
	out.WriteString("package " + name + "\n\nimport (\n")
	for _, u := range slices.Sorted(maps.Keys(used)) {
		fmt.Fprintf(&out, "\t%q\n", importPaths[u])
	}
	return out.String() + ")\n\n" + body.String(), nil
}
