// Package review reports the uncommitted changes of a Git checkout for review
// without modifying it or running repository-configured programs.
package review

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// Report describes one checkout. Field names form the JSON contract.
type Report struct {
	Root   string `json:"root"`
	Head   string `json:"head"`
	Branch string `json:"branch"`
	Files  []File `json:"files"`
}

// File is one changed path. Status is Git's porcelain v2 XY code: "." means
// unmodified, "??" untracked. Truncated reports that Diff is incomplete or
// omitted because a limit was reached.
type File struct {
	Path      string `json:"path"`
	Status    string `json:"status"`
	Diff      string `json:"diff"`
	Truncated bool   `json:"truncated"`
}

// Options bound the work. Zero values select the defaults.
type Options struct {
	// Untracked includes the contents of untracked files. Without it they
	// are listed with an empty diff.
	Untracked bool
	// MaxFileDiff caps one file's diff in bytes.
	MaxFileDiff int
	// MaxTotalDiff caps the sum of all diffs in bytes.
	MaxTotalDiff int
	// MaxFiles caps how many files receive a diff; the rest are listed
	// with Truncated set.
	MaxFiles int
	// MaxStatus caps git status output in bytes; beyond it Inspect fails.
	MaxStatus int
}

// Default limits.
const (
	DefaultMaxFileDiff  = 256 << 10
	DefaultMaxTotalDiff = 4 << 20
	DefaultMaxFiles     = 500
	DefaultMaxStatus    = 8 << 20
)

// ErrNotRepository reports a directory outside any Git work tree.
var ErrNotRepository = errors.New("not inside a git work tree")

func (o Options) withDefaults() Options {
	if o.MaxFileDiff <= 0 {
		o.MaxFileDiff = DefaultMaxFileDiff
	}
	if o.MaxTotalDiff <= 0 {
		o.MaxTotalDiff = DefaultMaxTotalDiff
	}
	if o.MaxFiles <= 0 {
		o.MaxFiles = DefaultMaxFiles
	}
	if o.MaxStatus <= 0 {
		o.MaxStatus = DefaultMaxStatus
	}
	return o
}

// Inspect reports the checkout containing dir.
func Inspect(ctx context.Context, dir string, opts Options) (Report, error) {
	opts = opts.withDefaults()
	info, err := os.Stat(dir)
	if err != nil {
		return Report{}, err
	}
	if !info.IsDir() {
		return Report{}, fmt.Errorf("%s is not a directory", dir)
	}
	g := runner{env: gitEnv()}

	out, err := g.small(ctx, dir, "rev-parse", "--is-inside-work-tree", "--show-toplevel", "--show-object-format")
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if err != nil || len(lines) != 3 || lines[0] != "true" || lines[1] == "" {
		return Report{}, fmt.Errorf("%s: %w", dir, ErrNotRepository)
	}
	root := lines[1]
	switch lines[2] {
	case "sha1":
		g.emptyTree = emptyTreeSHA1
	case "sha256":
		g.emptyTree = emptyTreeSHA256
	default:
		return Report{}, fmt.Errorf("unsupported object format %q", lines[2])
	}
	g.root = root
	if err = g.disableFilters(ctx); err != nil {
		return Report{}, err
	}
	rep := Report{Root: root, Files: []File{}}

	// An unborn branch compares against the empty tree.
	base := g.emptyTree
	if head, headErr := g.small(ctx, root, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"); headErr == nil {
		rep.Head = strings.TrimSpace(head)
		base = rep.Head
	}
	if branch, branchErr := g.small(ctx, root, "symbolic-ref", "--quiet", "--short", "HEAD"); branchErr == nil {
		rep.Branch = strings.TrimSpace(branch)
	}

	st, err := g.run(ctx, root, opts.MaxStatus,
		"status", "--porcelain=v2", "-z", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return Report{}, err
	}
	if st.truncated {
		return Report{}, fmt.Errorf("git status output exceeds %d bytes", opts.MaxStatus)
	}
	entries, err := parseStatus(st.data)
	if err != nil {
		return Report{}, err
	}

	rep.Files, err = g.files(ctx, base, entries, opts)
	if err != nil {
		return Report{}, err
	}
	return rep, nil
}

// files renders a diff per entry within the limits.
func (g runner) files(ctx context.Context, base string, entries []entry, opts Options) ([]File, error) {
	var rootFS *os.Root
	if opts.Untracked {
		var err error
		rootFS, err = os.OpenRoot(g.root)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rootFS.Close() }()
	}

	files := make([]File, 0, len(entries))
	remaining := opts.MaxTotalDiff
	for i, e := range entries {
		f := File{Path: e.path, Status: e.status}
		untracked := e.status == "??"
		switch {
		case untracked && !opts.Untracked:
			// Listed without contents by request.
		case i >= opts.MaxFiles || remaining <= 0:
			f.Truncated = true
		default:
			limit := min(opts.MaxFileDiff, remaining)
			var d []byte
			var err error
			if untracked {
				d, f.Truncated, err = untrackedDiff(rootFS, e.path, limit)
			} else {
				d, f.Truncated, err = g.diff(ctx, base, e, limit)
			}
			if err != nil {
				return nil, fmt.Errorf("diff %q: %w", e.path, err)
			}
			f.Diff = string(d)
			remaining -= len(d)
		}
		files = append(files, f)
	}
	return files, nil
}

type entry struct {
	status string
	path   string
	orig   string // source path of a rename or copy
}

// parseStatus reads `git status --porcelain=v2 -z` output.
func parseStatus(data []byte) ([]entry, error) {
	var entries []entry
	fields := bytes.Split(data, []byte{0})
	for i := 0; i < len(fields); i++ {
		rec := string(fields[i])
		if rec == "" {
			continue
		}
		var e entry
		switch rec[0] {
		case '1': // 1 XY sub mH mI mW hH hI path
			parts := strings.SplitN(rec, " ", 9)
			if len(parts) != 9 {
				return nil, fmt.Errorf("unexpected status record %q", rec)
			}
			e = entry{status: parts[1], path: parts[8]}
		case '2': // 2 XY sub mH mI mW hH hI Xscore path NUL orig
			parts := strings.SplitN(rec, " ", 10)
			if len(parts) != 10 || i+1 >= len(fields) {
				return nil, fmt.Errorf("unexpected status record %q", rec)
			}
			i++
			e = entry{status: parts[1], path: parts[9], orig: string(fields[i])}
		case 'u': // u XY sub m1 m2 m3 mW h1 h2 h3 path
			parts := strings.SplitN(rec, " ", 11)
			if len(parts) != 11 {
				return nil, fmt.Errorf("unexpected status record %q", rec)
			}
			e = entry{status: parts[1], path: parts[10]}
		case '?':
			e = entry{status: "??", path: strings.TrimPrefix(rec, "? ")}
		case '!', '#':
			continue
		default:
			return nil, fmt.Errorf("unexpected status record %q", rec)
		}
		entries = append(entries, e)
	}
	return entries, nil
}

// diff compares base with the working tree for one entry, which covers both
// staged and unstaged changes.
func (g runner) diff(ctx context.Context, base string, e entry, limit int) ([]byte, bool, error) {
	args := []string{
		"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--submodule=short",
		"--src-prefix=a/", "--dst-prefix=b/", "--no-relative", "-M",
		base, "--", ":(literal)" + e.path,
	}
	if e.orig != "" {
		args = append(args, ":(literal)"+e.orig)
	}
	out, err := g.run(ctx, g.root, limit, args...)
	if err != nil {
		return nil, false, err
	}
	return out.data, out.truncated, nil
}

// untrackedDiff renders a new-file diff without following symlinks or
// leaving the checkout.
func untrackedDiff(root *os.Root, path string, limit int) ([]byte, bool, error) {
	info, err := root.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil // removed since status
		}
		return nil, false, err
	}
	var content []byte
	mode := "100644"
	truncated := false
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		mode = "120000"
		target, err := root.Readlink(path)
		if err != nil {
			return nil, false, err
		}
		content = []byte(target)
	case info.Mode().IsRegular():
		if info.Mode()&0o111 != 0 {
			mode = "100755"
		}
		f, err := root.Open(path)
		if err != nil {
			return nil, false, err
		}
		content, err = io.ReadAll(io.LimitReader(f, int64(limit)+1))
		_ = f.Close()
		if err != nil {
			return nil, false, err
		}
		if len(content) > limit {
			content = content[:limit]
			truncated = true
		}
	default:
		return nil, false, nil
	}

	var b bytes.Buffer
	fmt.Fprintf(&b, "diff --git a/%s b/%s\nnew file mode %s\n", path, path, mode)
	if bytes.IndexByte(content[:min(len(content), 8000)], 0) >= 0 {
		fmt.Fprintf(&b, "Binary files /dev/null and b/%s differ\n", path)
		return clip(b.Bytes(), limit, truncated)
	}
	if len(content) > 0 {
		lines := strings.SplitAfter(string(content), "\n")
		if lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
		fmt.Fprintf(&b, "--- /dev/null\n+++ b/%s\n@@ -0,0 +1", path)
		if len(lines) != 1 {
			b.WriteString("," + strconv.Itoa(len(lines)))
		}
		b.WriteString(" @@\n")
		for _, l := range lines {
			b.WriteString("+" + l)
		}
		if !strings.HasSuffix(lines[len(lines)-1], "\n") {
			b.WriteString("\n\\ No newline at end of file\n")
		}
	}
	return clip(b.Bytes(), limit, truncated)
}

func clip(b []byte, limit int, truncated bool) ([]byte, bool, error) {
	if len(b) > limit {
		return b[:limit], true, nil
	}
	return b, truncated, nil
}

// Empty trees per object format. Reading attributes from an empty tree
// ignores the checkout's .gitattributes.
const (
	emptyTreeSHA1   = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
	emptyTreeSHA256 = "6ef19b41225c5369f1c104d45d8d85efa9b057b53b14b4b9b939dd74decc5321"
)

type runner struct {
	env       []string
	root      string
	emptyTree string   // attribute source once the format is known
	overrides []string // extra -c options
}

type output struct {
	data      []byte
	truncated bool
}

// disableFilters blanks every configured filter driver. Attributes from
// $GIT_DIR/info/attributes still apply despite --attr-source, and a clean
// filter would otherwise run while diffing stat-dirty files.
func (g *runner) disableFilters(ctx context.Context) error {
	out, err := g.run(ctx, g.root, 1<<20, "config", "--null", "--name-only",
		"--get-regexp", `^filter\..*\.(clean|smudge|process|required)$`)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return nil // none configured
		}
		return err
	}
	if out.truncated {
		return errors.New("git filter configuration exceeds limit")
	}
	seen := map[string]bool{}
	for _, key := range strings.Split(string(out.data), "\x00") {
		dot := strings.LastIndexByte(key, '.')
		if dot < 0 || seen[key[:dot]] {
			continue
		}
		name := key[:dot]
		seen[name] = true
		g.overrides = append(g.overrides,
			"-c", name+".clean=", "-c", name+".smudge=",
			"-c", name+".process=", "-c", name+".required=false")
	}
	return nil
}

func (g runner) small(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := g.run(ctx, dir, 64<<10, args...)
	if err != nil {
		return "", err
	}
	return string(out.data), nil
}

// run executes git with hardening options, keeping at most limit bytes of
// stdout. Exceeding the limit stops git and sets truncated.
func (g runner) run(ctx context.Context, dir string, limit int, args ...string) (output, error) {
	full := []string{"--no-pager", "--no-optional-locks"}
	if g.emptyTree != "" {
		full = append(full, "--attr-source="+g.emptyTree)
	}
	full = append(full,
		"-c", "core.fsmonitor=false",
		"-c", "core.untrackedCache=false",
		"-c", "core.attributesFile="+os.DevNull,
	)
	full = append(full, g.overrides...)
	full = append(full, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Dir = dir
	cmd.Env = g.env
	stdout := &capped{limit: limit}
	stderr := &capped{limit: 4 << 10, quiet: true}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	if stdout.over {
		// git was stopped by the closed pipe; what was kept is valid.
		return output{data: stdout.buf.Bytes(), truncated: true}, nil
	}
	if err != nil {
		if ctx.Err() != nil {
			return output{}, ctx.Err()
		}
		msg := strings.TrimSpace(stderr.buf.String())
		return output{}, fmt.Errorf("git %s: %w: %s", args[0], err, msg)
	}
	return output{data: stdout.buf.Bytes()}, nil
}

// capped keeps up to limit bytes and fails the write beyond it, which closes
// the pipe and stops the producer.
type capped struct {
	buf   bytes.Buffer
	limit int
	over  bool
	quiet bool // discard the excess instead of failing
}

var errCapped = errors.New("output limit reached")

func (c *capped) Write(p []byte) (int, error) {
	room := c.limit - c.buf.Len()
	if len(p) <= room {
		return c.buf.Write(p)
	}
	c.buf.Write(p[:max(room, 0)])
	if c.quiet {
		return len(p), nil
	}
	c.over = true
	return max(room, 0), errCapped
}

// gitEnv drops inherited GIT_* variables, which could redirect the
// repository or select an external diff program, and disables prompts.
func gitEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GIT_") {
			continue
		}
		env = append(env, kv)
	}
	return append(env,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_ATTR_NOSYSTEM=1",
		"LC_ALL=C",
	)
}
