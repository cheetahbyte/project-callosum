//go:build darwin || linux

package background

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// servicePATH is where services find programs. It is the PATH that agents'
// shell commands get, never the one of the shell that installs a service.
const servicePATH = "/usr/local/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin"

// A definition starts with a mark that holds the digest of the rest. It
// tells our definitions from others and from ones that were edited since; it
// is no protection against this user, who can write both.
const mark = "Written by callosum, which leaves an edited file alone. sha256:"

var (
	noDigest = bytes.Repeat([]byte("0"), sha256.Size*2)
	markLine = regexp.MustCompile(regexp.QuoteMeta(mark) + `[0-9a-f]{64}`)
)

// seal puts the digest into the first mark of a rendered definition.
func seal(label string, content []byte) []byte {
	at := markLine.FindIndex(content)
	if at == nil {
		return nil
	}
	digest := at[0] + len(mark)
	content = bytes.Clone(content)
	copy(content[digest:], noDigest)
	sum := sha256.Sum256(append([]byte(label+"\n"), content...))
	hex.Encode(content[digest:], sum[:])
	return content
}

// readDefinition returns the definition at path, or nil when there is none.
// It fails for anything that this package did not write for label.
func readDefinition(path, label string, uid int) ([]byte, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	foreign := fmt.Errorf("%s was not written by callosum or was changed since; it was left as it is. Move it away to continue", path)
	if by, ok := owner(info); !ok || by != uid || !info.Mode().IsRegular() || info.Mode().Perm()&0o022 != 0 {
		return nil, foreign
	}
	content, err := os.ReadFile(path) //nolint:gosec // A regular file of this user in the service manager's directory.
	if err != nil {
		return nil, err
	}
	if sealed := seal(label, content); sealed == nil || !bytes.Equal(sealed, content) {
		return nil, foreign
	}
	return content, nil
}

// writeDefinition replaces the definition at path in one step.
func writeDefinition(path string, content []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".callosum-*") // mode 0600
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(content)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// restartsOnError reports whether a job starts again after it exits with an
// error, as a hub must until its address is up. A connector retries its
// connections itself, so its error is final, such as when every pairing was
// revoked: it starts again only after a crash or at the next login.
func restartsOnError(job Job) bool { return job.Role != RoleConnector }

// driverDir undoes what environment does to PATH.
func driverDir(path string) (string, error) {
	if path == servicePATH {
		return "", nil
	}
	dir, ok := strings.CutSuffix(path, ":"+servicePATH)
	if !ok || dir == "" {
		return "", errors.New("its PATH is not one that callosum sets")
	}
	return dir, nil
}

type variable struct{ name, value string }

// environment is all that a definition sets.
func environment(job Job) []variable {
	path := servicePATH
	if job.DriverDir != "" {
		path = job.DriverDir + ":" + path
	}
	env := []variable{{"PATH", path}}
	if job.DataDir != "" {
		env = append(env, variable{"CALLOSUM_HOME", job.DataDir})
	}
	return env
}
