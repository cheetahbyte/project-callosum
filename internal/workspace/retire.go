package workspace

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Places a checkout can be found at after an interrupted retirement.
const (
	PlaceOriginal  = "original"
	PlaceRecovered = "recovered"
	PlaceUnknown   = "unknown"
)

const (
	creationFile    = "callosum-managed"
	savedReflogFile = "callosum-branch-reflog"
	settleTimeout   = 2 * time.Minute
)

// ErrNotManaged reports a checkout that is not provably the one the runtime
// created together with its branch.
var ErrNotManaged = errors.New("the checkout is not provably runtime-created")

// ErrNotRetired reports a checkout that already is at its original path
// without a retirement lock.
var ErrNotRetired = errors.New("the checkout is not retired")

type (
	// Creation proves that the runtime created a worktree and its branch
	// together. BranchStart is the oldest reflog line of the branch.
	Creation struct {
		Token       string `json:"token"`
		Branch      string `json:"branch"`
		Base        string `json:"base"`
		GitDir      string `json:"git_dir"`
		BranchStart string `json:"branch_start"`
		Device      uint64 `json:"device"`
		Inode       uint64 `json:"inode"`
	}
	// Retirement moves the checkout at Path to Recovery. Repository is the
	// common Git directory and Tip the verified commit of Branch.
	Retirement struct {
		Repository, Path, Recovery, Branch, Tip string
		Created                                 Creation
	}
)

func notManaged(why string) error { return fmt.Errorf("%w: %s", ErrNotManaged, why) }

func captureCreation(ctx context.Context, l Linked, branch string) (Creation, error) {
	c := Creation{Token: rand.Text(), Branch: branch, Base: l.Base}
	info, err := os.Lstat(l.Path)
	if err != nil {
		return Creation{}, err
	}
	var ok bool
	if c.Device, c.Inode, ok = directoryID(info); !ok {
		return Creation{}, notManaged("the platform does not identify directories")
	}
	if c.GitDir, err = inspectGit(ctx, l.Path, "rev-parse", "--absolute-git-dir"); err != nil {
		return Creation{}, err
	}
	if c.BranchStart, err = oldestReflog(l.Repository, branch); err != nil {
		return Creation{}, err
	}
	if err = writeAtomic(filepath.Join(c.GitDir, creationFile), c.Token+"\n"); err != nil {
		return Creation{}, err
	}
	return c, VerifyCreation(ctx, l.Path, c)
}

// VerifyCreation returns nil only while the directory at path, its private Git
// directory and its branch are all still the ones c describes. Any other
// answer wraps ErrNotManaged or the context's error.
func VerifyCreation(ctx context.Context, path string, c Creation) error {
	if err := verifyDirectory(ctx, path, c); err != nil {
		return err
	}
	common, err := commonDir(ctx, path)
	if err != nil {
		return unverified(ctx, "its repository could not be read")
	}
	if !startsWith(common, c) {
		return notManaged("branch " + c.Branch + " was created again or lost the record of its creation")
	}
	return nil
}

func startsWith(common string, c Creation) bool {
	start, err := oldestReflog(common, c.Branch)
	return err == nil && start == c.BranchStart
}

func unverified(ctx context.Context, why string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return notManaged(why)
}

func verifyDirectory(ctx context.Context, path string, c Creation) error {
	if c.Token == "" || c.Branch == "" || c.BranchStart == "" || !filepath.IsAbs(c.GitDir) {
		return notManaged("no proof of its creation was recorded")
	}
	if same, err := c.holds(path); err != nil {
		return notManaged("its directory could not be read")
	} else if !same {
		return notManaged("its directory is missing or was replaced")
	}
	out, err := inspectGit(ctx, path, "rev-parse", "--show-prefix", "--is-inside-work-tree", "--absolute-git-dir")
	gitDir, ok := strings.CutPrefix(out, "\ntrue\n")
	if err != nil || !ok {
		return unverified(ctx, "it is no longer a Git checkout")
	}
	if !samePath(gitDir, c.GitDir) {
		return notManaged("it belongs to another Git directory")
	}
	if !c.marked() {
		return notManaged("its Git directory does not carry the creation token")
	}
	return nil
}

func (c Creation) marked() bool {
	token, err := os.ReadFile(filepath.Join(c.GitDir, creationFile))
	return err == nil && c.Token != "" && strings.TrimSpace(string(token)) == c.Token
}

func (c Creation) holds(path string) (bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return false, nil
		}
		return false, err
	}
	device, inode, ok := directoryID(info)
	return ok && device == c.Device && inode == c.Inode, nil
}

func samePath(a, b string) bool {
	x, err := os.Stat(a) //nolint:gosec // G703: compares identity only and opens nothing.
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

func commonDir(ctx context.Context, dir string) (string, error) {
	return inspectGit(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
}

// Repository returns the canonical common Git directory of dir.
func Repository(ctx context.Context, dir string) (string, error) {
	common, err := commonDir(ctx, dir)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(common)
}

// LocalBranch returns the commit of a local branch, empty when it does not
// exist or is symbolic.
func LocalBranch(ctx context.Context, dir, branch string) (string, error) {
	ref, err := readBranch(ctx, dir, branch)
	if err != nil || ref.symbolic {
		return "", err
	}
	return ref.commit, nil
}

func branchReflog(common, branch string) string {
	return filepath.Join(common, "logs", "refs", "heads", filepath.FromSlash(branch))
}

func oldestReflog(common, branch string) (string, error) {
	log, err := os.ReadFile(branchReflog(common, branch))
	if err != nil {
		return "", err
	}
	line, _, ok := strings.Cut(string(log), "\n")
	if !ok || line == "" {
		return "", errors.New("the branch reflog is empty")
	}
	return line, nil
}

// Fingerprint identifies the state of HEAD, its branch and both reflogs of the
// checkout at path. Reading the checkout does not change it.
func Fingerprint(ctx context.Context, path string) (string, error) {
	gitDir, err := inspectGit(ctx, path, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", err
	}
	common, err := commonDir(ctx, path)
	if err != nil {
		return "", err
	}
	if _, err = os.Lstat(filepath.Join(common, "reftable")); !errors.Is(err, os.ErrNotExist) {
		return "", errors.New("the reflogs of this repository are not readable as files")
	}
	head, err := readHead(ctx, path)
	if err != nil {
		return "", err
	}
	parts := []string{head.branch, head.commit}
	logs := []string{filepath.Join(gitDir, "logs", "HEAD")}
	if head.branch != "" {
		logs = append(logs, branchReflog(common, head.branch))
	}
	for _, name := range logs {
		log, readErr := os.ReadFile(name) //nolint:gosec // G304: a reflog of the inspected repository.
		if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
			return "", readErr
		}
		parts = append(parts, fmt.Sprint(readErr == nil), string(log))
	}
	hash := sha256.New()
	for _, part := range parts {
		_, _ = fmt.Fprintf(hash, "%d:%s", len(part), part)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

type headState struct {
	branch string // empty when detached
	commit string // empty when unborn
}

func readHead(ctx context.Context, dir string) (headState, error) {
	ref, err := inspectGit(ctx, dir, "symbolic-ref", "--quiet", "HEAD")
	if err != nil && !answeredNo(err) {
		return headState{}, err
	}
	commit, err := inspectGit(ctx, dir, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil && !answeredNo(err) {
		return headState{}, err
	}
	return headState{branch: strings.TrimPrefix(ref, "refs/heads/"), commit: commit}, nil
}

// RetireCheckout moves the checkout to its recovery path by rename and
// detaches its HEAD at the tip, discarding nothing. The caller has just
// inspected the checkout and keeps other runtime work out of it. A non-empty
// late describes what changed meanwhile and is preserved at the recovery path.
// After the rename it settles the result even if ctx is cancelled.
func RetireCheckout(ctx context.Context, r Retirement, barrier func(string)) (late string, err error) {
	if err = r.check(ctx); err != nil {
		return "", err
	}
	settled, cancel := settling(ctx)
	defer cancel()
	if err = r.lock(ctx, r.Path); err != nil {
		return "", errors.Join(err, r.unlock(settled, r.Path))
	}
	signal(barrier, "retire-before-move")
	if err = ctx.Err(); err != nil {
		return "", errors.Join(err, r.unlock(settled, r.Path))
	}
	if stranded, moveErr := r.Created.move(r.Path, r.Recovery); moveErr != nil {
		if stranded {
			return "", moveErr
		}
		return "", errors.Join(moveErr, r.unlock(settled, r.Path))
	}
	signal(barrier, "retire-after-move")
	return r.finish(settled, barrier)
}

func (r Retirement) check(ctx context.Context) error {
	if !filepath.IsAbs(r.Path) || !filepath.IsAbs(r.Recovery) || r.Branch == "" || r.Branch != r.Created.Branch || !commitID(r.Tip) {
		return fmt.Errorf("incomplete retirement of %s: %w", r.Path, ErrInvalid)
	}
	if err := VerifyCreation(ctx, r.Path, r.Created); err != nil {
		return err
	}
	common, err := commonDir(ctx, r.Path)
	if err != nil {
		return err
	}
	if !samePath(common, r.Repository) {
		return notManaged("it belongs to another repository")
	}
	head, err := readHead(ctx, r.Path)
	if err != nil {
		return err
	}
	if head != (headState{branch: r.Branch, commit: r.Tip}) {
		return fmt.Errorf("the checkout is no longer on %s at %s", r.Branch, r.Tip)
	}
	if reason, locked, lockErr := r.lockReason(); lockErr != nil {
		return lockErr
	} else if locked {
		return fmt.Errorf("the checkout is already locked: %s", reason)
	}
	if err = vacant(r.Recovery); err != nil {
		return err
	}
	if within(r.Path, r.Recovery) {
		return fmt.Errorf("the recovery path is inside the checkout: %w", ErrInvalid)
	}
	parent := filepath.Dir(r.Recovery)
	if err = os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	info, err := os.Stat(parent)
	if err != nil {
		return err
	}
	if device, _, ok := directoryID(info); !ok || device != r.Created.Device {
		return fmt.Errorf("the recovery path is on another file system: %w", syscall.EXDEV)
	}
	return nil
}

func vacant(path string) error {
	_, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%s is occupied", path)
}

func signal(barrier func(string), step string) {
	if barrier != nil {
		barrier(step)
	}
}

func settling(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
}

// move renames the checkout and confirms what was moved. It reports stranded
// when something else was moved and could not be put back.
func (c Creation) move(from, to string) (stranded bool, err error) {
	if err = vacant(to); err != nil {
		return false, err
	}
	if err = os.Rename(from, to); err != nil {
		return false, err
	}
	if same, holdErr := c.holds(to); holdErr == nil && same {
		return false, nil
	}
	if err = vacant(from); err == nil {
		err = os.Rename(to, from)
	}
	if err != nil {
		return true, fmt.Errorf("another directory replaced the checkout and is now at %s: %w", to, err)
	}
	return false, notManaged("another directory replaced it; that directory was put back")
}

func (r Retirement) finish(ctx context.Context, barrier func(string)) (string, error) {
	late, err := r.settle(ctx, barrier)
	if err != nil {
		return "", fmt.Errorf("the checkout is preserved at %s but its retirement is unfinished: %w", r.Recovery, err)
	}
	return late, nil
}

func (r Retirement) settle(ctx context.Context, barrier func(string)) (string, error) {
	if err := r.register(r.Path, r.Recovery); err != nil {
		return "", err
	}
	if err := verifyDirectory(ctx, r.Recovery, r.Created); err != nil {
		return "", err
	}
	if _, locked, err := r.lockReason(); err != nil {
		return "", err
	} else if !locked {
		if err = r.lock(ctx, r.Recovery); err != nil {
			return "", err
		}
	}
	if err := r.saveReflog(); err != nil {
		return "", err
	}
	head, err := readHead(ctx, r.Recovery)
	if err != nil {
		return "", err
	}
	if head == (headState{branch: r.Branch, commit: r.Tip}) {
		if err = writeGit(ctx, r.Recovery, "", "update-ref", "-m", "callosum: retire checkout", "--no-deref", "HEAD", r.Tip, r.Tip); err != nil {
			return "", err
		}
		signal(barrier, "retire-after-detach")
	}
	return r.late(ctx)
}

func (r Retirement) late(ctx context.Context) (string, error) {
	var found []string
	head, err := readHead(ctx, r.Recovery)
	if err != nil {
		return "", err
	}
	if head != (headState{commit: r.Tip}) {
		at := head.commit
		if head.branch != "" {
			at = strings.TrimSpace(head.branch + " " + at)
		}
		found = append(found, "the retired checkout is now at "+at)
	}
	branch, err := readBranch(ctx, r.Repository, r.Branch)
	if err != nil {
		return "", err
	}
	if branch.commit != "" && branch.commit != r.Tip {
		found = append(found, "branch "+r.Branch+" moved to "+branch.commit)
	}
	state := CleanupCheckout{Path: r.Recovery}
	inspectState(ctx, &state)
	if err = ctx.Err(); err != nil {
		return "", err
	}
	for _, b := range state.Blockers {
		found = append(found, b.Detail)
	}
	if vacant(r.Path) != nil {
		found = append(found, "something new exists at "+r.Path)
	}
	return strings.Join(found, "; "), nil
}

// register points the worktree metadata at the checkout's new path. It
// replaces git worktree repair, which also rewrites unrelated worktrees.
func (r Retirement) register(from, to string) error {
	link := filepath.Join(to, ".git")
	content, err := os.ReadFile(link) //nolint:gosec // G304: the Git link of the checkout being moved.
	if err != nil {
		return err
	}
	target, ok := strings.CutPrefix(strings.TrimRight(string(content), "\r\n"), "gitdir: ")
	if ok && !filepath.IsAbs(target) && samePath(filepath.Join(from, target), r.Created.GitDir) {
		if err = writeAtomic(link, "gitdir: "+r.Created.GitDir+"\n"); err != nil {
			return err
		}
	}
	registration := filepath.Join(r.Created.GitDir, "gitdir")
	if current, readErr := os.ReadFile(registration); readErr == nil && string(current) == link+"\n" { //nolint:gosec // G304: metadata of the verified worktree.
		return nil
	}
	return writeAtomic(registration, link+"\n")
}

func writeAtomic(path, content string) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".callosum-*")
	if err != nil {
		return err
	}
	_, err = file.WriteString(content)
	err = errors.Join(err, file.Sync(), file.Close())
	if err == nil {
		err = os.Rename(file.Name(), path)
	}
	if err != nil {
		_ = os.Remove(file.Name())
	}
	return err
}

func (r Retirement) saveReflog() error {
	log, err := os.ReadFile(branchReflog(r.Repository, r.Branch))
	if errors.Is(err, os.ErrNotExist) || err == nil && !strings.HasPrefix(string(log), r.Created.BranchStart+"\n") {
		return nil
	}
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(r.Created.GitDir, savedReflogFile), string(log))
}

func (r Retirement) lockReason() (reason string, locked bool, err error) {
	content, err := os.ReadFile(filepath.Join(r.Created.GitDir, "locked"))
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	return strings.TrimSpace(string(content)), err == nil, err
}

func (r Retirement) lock(ctx context.Context, path string) error {
	return writeGit(ctx, r.Repository, "", "worktree", "lock", "--reason", RetiredLockReason+", preserved at "+r.Recovery, "--", path)
}

func (r Retirement) unlock(ctx context.Context, path string) error {
	reason, locked, err := r.lockReason()
	if err != nil || !locked || !strings.HasPrefix(reason, RetiredLockReason) {
		return err
	}
	return writeGit(ctx, r.Repository, "", "worktree", "unlock", "--", path)
}

// LocateCheckout tells where the exact checkout of r is now.
func LocateCheckout(ctx context.Context, r Retirement) (place string, err error) {
	if err = ctx.Err(); err != nil {
		return PlaceUnknown, err
	}
	if !r.Created.marked() {
		return PlaceUnknown, nil
	}
	for _, at := range []struct{ place, path string }{{PlaceRecovered, r.Recovery}, {PlaceOriginal, r.Path}} {
		same, holdErr := r.Created.holds(at.path)
		if holdErr != nil {
			return PlaceUnknown, holdErr
		}
		if same {
			return at.place, nil
		}
	}
	return PlaceUnknown, nil
}

// FinishRetirement completes an interrupted RetireCheckout whose checkout
// already is at its recovery path. Repeating it is harmless.
func FinishRetirement(ctx context.Context, r Retirement) (late string, err error) {
	place, err := LocateCheckout(ctx, r)
	if err != nil {
		return "", err
	}
	if place != PlaceRecovered {
		return "", fmt.Errorf("the retired checkout is not at %s", r.Recovery)
	}
	settled, cancel := settling(ctx)
	defer cancel()
	return r.finish(settled, nil)
}

// AbandonRetirement removes the retirement lock of a checkout that was not
// moved. It leaves any other lock alone.
func AbandonRetirement(ctx context.Context, r Retirement) error {
	place, err := LocateCheckout(ctx, r)
	if err != nil {
		return err
	}
	if place != PlaceOriginal {
		return fmt.Errorf("the checkout is not at %s", r.Path)
	}
	settled, cancel := settling(ctx)
	defer cancel()
	return r.unlock(settled, r.Path)
}

// RetireBranch deletes the local branch of a retired checkout if it is still
// at the verified tip, merged into target and unused. proof is the squash
// commit, or empty for an ancestry merge. detail tells why it was kept.
func RetireBranch(ctx context.Context, r Retirement, target, proof string, barrier func(string)) (deleted bool, detail string, err error) {
	place, err := LocateCheckout(ctx, r)
	if err != nil {
		return false, "", err
	}
	if place != PlaceRecovered {
		return false, "the retired checkout is not at its recovery path", nil
	}
	integrated, detail, err := r.keepBranch(ctx, target, proof)
	if err != nil || detail != "" {
		return false, detail, err
	}
	signal(barrier, "branch-before-delete")
	if err = ctx.Err(); err != nil {
		return false, "", err
	}
	if err = r.saveReflog(); err != nil {
		return false, "", err
	}
	settled, cancel := settling(ctx)
	defer cancel()
	script := fmt.Sprintf("start\noption no-deref\nverify refs/heads/%s %s\noption no-deref\ndelete refs/heads/%s %s\nprepare\ncommit\n", target, integrated, r.Branch, r.Tip)
	if err = writeGit(settled, r.Repository, script, "update-ref", "--stdin"); err != nil {
		return r.explainKept(settled, target, integrated, err)
	}
	return r.confirmUnused(settled)
}

// keepBranch returns the commit of target the branch is merged into, or why
// the branch must stay.
func (r Retirement) keepBranch(ctx context.Context, target, proof string) (integrated, detail string, err error) {
	branch, err := readBranch(ctx, r.Repository, r.Branch)
	if err != nil {
		return "", "", err
	}
	into, err := readBranch(ctx, r.Repository, target)
	if err != nil {
		return "", "", err
	}
	standard, err := defaultBranch(ctx, r.Repository)
	if err != nil {
		return "", "", err
	}
	switch {
	case branch.commit == "":
		return "", "the branch does not exist", nil
	case branch.symbolic:
		return "", "the branch is a symbolic reference", nil
	case branch.commit != r.Tip:
		return "", "the branch moved to " + branch.commit, nil
	case !startsWith(r.Repository, r.Created):
		return "", "the branch is not provably the one created with the checkout", nil
	case r.Branch == target:
		return "", "this is the integration branch", nil
	case r.Branch == standard:
		return "", "this is the default branch of origin", nil
	case into.commit == "" || into.symbolic:
		return "", "the integration branch is missing or symbolic", nil
	case proof != "" && !commitID(proof):
		return "", "the squash proof is not an exact commit", nil
	}
	user, err := branchUser(ctx, r.Repository, r.Branch)
	if err != nil {
		return "", "", err
	}
	if user != "" {
		return "", "the branch is in use at " + user, nil
	}
	merged := r.Tip
	if proof != "" {
		merged = proof
	}
	reached, err := ancestor(ctx, r.Repository, merged, into.commit)
	if ctx.Err() != nil {
		return "", "", ctx.Err()
	}
	if err != nil || !reached {
		return "", "the branch is no longer provably merged into " + target, nil //nolint:nilerr // An unreadable ancestry is a reason to keep the branch.
	}
	return into.commit, "", nil
}

func (r Retirement) explainKept(ctx context.Context, target, integrated string, failure error) (bool, string, error) {
	branch, err := readBranch(ctx, r.Repository, r.Branch)
	if err != nil {
		return false, "", errors.Join(failure, err)
	}
	into, err := readBranch(ctx, r.Repository, target)
	switch {
	case err != nil:
		return false, "", errors.Join(failure, err)
	case branch.commit == "":
		return false, "the branch is gone, but its deletion was not confirmed", nil
	case branch.commit != r.Tip:
		return false, "the branch moved to " + branch.commit, nil
	case into.commit != integrated:
		return false, "the integration branch moved during the deletion", nil
	}
	return false, "Git refused to delete the branch", failure
}

func (r Retirement) confirmUnused(ctx context.Context) (bool, string, error) {
	user, err := branchUser(ctx, r.Repository, r.Branch)
	if err != nil {
		return true, "the branch was deleted at " + r.Tip + ", but its use could not be checked again", err
	}
	if user == "" {
		return true, "", nil
	}
	failure := writeGit(ctx, r.Repository, "create refs/heads/"+r.Branch+" "+r.Tip+"\n", "update-ref", "--stdin")
	branch, err := readBranch(ctx, r.Repository, r.Branch)
	switch {
	case err != nil || branch.commit == "":
		return true, "the branch was deleted at " + r.Tip + " while " + user + " began using it", errors.Join(failure, err)
	case branch.commit != r.Tip:
		return false, "the branch was recreated at " + branch.commit + " by its user at " + user, nil
	}
	return false, "the branch was put back because " + user + " began using it", nil
}

// branchUser names a worktree that has the branch checked out or is rebasing
// or bisecting it, also when its directory is missing.
func branchUser(ctx context.Context, repository, branch string) (string, error) {
	ref := "refs/heads/" + branch
	list, err := inspectGit(ctx, repository, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return "", err
	}
	path := ""
	for field := range strings.SplitSeq(list, "\x00") {
		if at, ok := strings.CutPrefix(field, "worktree "); ok {
			path = at
		} else if field == "branch "+ref {
			return path, nil
		}
	}
	linked, err := os.ReadDir(filepath.Join(repository, "worktrees"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	dirs := []string{repository}
	for _, entry := range linked {
		if entry.IsDir() {
			dirs = append(dirs, filepath.Join(repository, "worktrees", entry.Name()))
		}
	}
	for _, dir := range dirs {
		if used, readErr := recordsBranch(dir, branch); readErr != nil || used {
			return dir, readErr
		}
	}
	return "", nil
}

func recordsBranch(gitDir, branch string) (bool, error) {
	ref := "refs/heads/" + branch
	for _, name := range []string{"HEAD", "rebase-merge/head-name", "rebase-merge/update-refs", "rebase-apply/head-name", "BISECT_START"} {
		content, err := os.ReadFile(filepath.Join(gitDir, filepath.FromSlash(name))) //nolint:gosec // G304: fixed state files of the repository's worktrees.
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
		for line := range strings.Lines(string(content)) {
			line = strings.TrimPrefix(strings.TrimSpace(line), "ref: ")
			if line == ref || name == "BISECT_START" && line == branch {
				return true, nil
			}
		}
	}
	return false, nil
}

// RestoreCheckout moves a retired checkout back to its original path. It puts
// HEAD back on the branch only if both are still at the tip or the branch is
// absent; otherwise HEAD stays detached. An interrupted restore can be
// repeated.
func RestoreCheckout(ctx context.Context, r Retirement) error {
	place, err := LocateCheckout(ctx, r)
	if err != nil {
		return err
	}
	settled, cancel := settling(ctx)
	defer cancel()
	switch place {
	case PlaceRecovered:
		if err = vacant(r.Path); err != nil {
			return err
		}
		if err = r.register(r.Path, r.Recovery); err != nil {
			return err
		}
		if err = verifyDirectory(settled, r.Recovery, r.Created); err != nil {
			return err
		}
		if err = os.MkdirAll(filepath.Dir(r.Path), 0o700); err != nil {
			return err
		}
		if _, err = r.Created.move(r.Recovery, r.Path); err != nil {
			return err
		}
	case PlaceOriginal:
		if reason, _, lockErr := r.lockReason(); lockErr != nil || !strings.HasPrefix(reason, RetiredLockReason) {
			return errors.Join(fmt.Errorf("%s already holds the checkout: %w", r.Path, ErrNotRetired), lockErr)
		}
	default:
		return fmt.Errorf("%s does not hold the retired checkout", r.Recovery)
	}
	if err = r.register(r.Recovery, r.Path); err != nil {
		return fmt.Errorf("the checkout is back at %s but not registered: %w", r.Path, err)
	}
	if err = verifyDirectory(settled, r.Path, r.Created); err != nil {
		return err
	}
	if err = r.reattach(settled); err == nil {
		err = r.unlock(settled, r.Path) // the lock marks a restore to be repeated
	}
	if err != nil {
		return fmt.Errorf("the checkout is back at %s but not fully restored: %w", r.Path, err)
	}
	return nil
}

func (r Retirement) reattach(ctx context.Context) error {
	head, err := readHead(ctx, r.Path)
	if err != nil || head != (headState{commit: r.Tip}) {
		return err
	}
	branch, err := readBranch(ctx, r.Repository, r.Branch)
	if err != nil {
		return err
	}
	user, err := branchUser(ctx, r.Repository, r.Branch)
	if err != nil || user != "" || branch.symbolic {
		return err
	}
	guard := "verify"
	switch branch.commit {
	case r.Tip:
	case "":
		guard = "create"
	default:
		return nil
	}
	const message = "callosum: restore checkout"
	guarded := fmt.Sprintf("%s refs/heads/%s %s\n", guard, r.Branch, r.Tip)
	err = writeGit(ctx, r.Path, fmt.Sprintf("start\n%soption no-deref\nsymref-update HEAD refs/heads/%s oid %s\nprepare\ncommit\n", guarded, r.Branch, r.Tip), "update-ref", "--stdin", "-m", message)
	if err == nil || !strings.Contains(err.Error(), "unknown command: symref-update") {
		return err
	}
	// Git before 2.46 cannot update a branch and a symbolic HEAD together.
	if err = writeGit(ctx, r.Path, guarded, "update-ref", "--stdin", "-m", message); err != nil {
		return err
	}
	return writeGit(ctx, r.Path, "", "symbolic-ref", "-m", message, "HEAD", "refs/heads/"+r.Branch)
}

// withoutHooks returns the environment that turns off every hook and the file
// system monitor. Hooks named in configuration ignore core.hooksPath and are
// disabled one by one.
func withoutHooks(ctx context.Context, dir string) ([]string, error) {
	names, err := inspectGit(ctx, dir, "config", "--null", "--name-only", "--get-regexp", `^hook\..*\.`)
	if err != nil && !answeredNo(err) {
		return nil, err
	}
	settings := [][2]string{{"core.hooksPath", os.DevNull}, {"core.fsmonitor", "false"}}
	for name := range strings.SplitSeq(names, "\x00") {
		if end := strings.LastIndexByte(name, '.'); end > 0 {
			settings = append(settings, [2]string{name[:end] + ".enabled", "false"})
		}
	}
	env := []string{fmt.Sprintf("GIT_CONFIG_COUNT=%d", len(settings))}
	for n, setting := range settings {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", n, setting[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", n, setting[1]))
	}
	return env, nil
}

// writeGit runs a changing git command without hooks, a file system monitor
// or replacement objects.
func writeGit(ctx context.Context, dir, input string, args ...string) error {
	quiet, err := withoutHooks(ctx, dir)
	if err != nil {
		return err
	}
	env := append(gitEnvironment(), "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_GRAFT_FILE="+os.DevNull, "LC_ALL=C")
	env = append(env, quiet...)
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-pager", "--no-replace-objects", "-C", dir}, args...)...) //nolint:gosec // G204: fixed git executable; callers pass fixed commands with verified refs, commit IDs and paths.
	cmd.Env = env
	cmd.Stdin = strings.NewReader(input)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
