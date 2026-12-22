package remote

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// tokenPrefix starts every bearer token: "cal1.<credential id>.<secret>".
const tokenPrefix = "cal1."

// Credential administration errors.
var (
	ErrUnknownClient     = errors.New("unknown client")
	ErrInvalidClientName = errors.New("client name must be 1 to 64 letters, digits, '.', '_' or '-', starting with a letter or digit")
	ErrClientNameUsed    = errors.New("client name is already used")
)

var clientName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// Credential describes one paired client. It holds no secret.
type Credential struct {
	ID        string
	Name      string
	CreatedAt time.Time
	RevokedAt time.Time // zero while the credential is live
}

// Revoked reports whether the credential was revoked.
func (c Credential) Revoked() bool { return !c.RevokedAt.IsZero() }

// record is the stored form of a credential.
type record struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Verifier  string     `json:"verifier"` // hex SHA-256 of the token's secret part
	CreatedAt time.Time  `json:"created_at"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
}

type registryFile struct {
	Credentials []record `json:"credentials"`
}

// Registry holds the credentials of one runtime and the open requests of
// each. One process owns the file. It is safe for concurrent use.
type Registry struct {
	path string

	// mu orders revocation against acceptance: Accept holds it shared while
	// a command commits, Revoke holds it exclusively.
	mu      sync.RWMutex
	records []record
	pending []pendingInvitation

	// open maps a credential ID to the cancel functions of its requests.
	openMu sync.Mutex
	open   map[string]map[uint64]context.CancelCauseFunc
	nextID uint64
}

// Open loads the registry stored at path, or starts an empty one when the
// file does not exist. The file is created on the first pairing.
func Open(path string) (*Registry, error) {
	r := &Registry{path: path, open: map[string]map[uint64]context.CancelCauseFunc{}}
	data, err := os.ReadFile(path) //nolint:gosec // G304: the path is the runtime's own configuration.
	if errors.Is(err, fs.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read client registry: %w", err)
	}
	var file registryFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("read client registry %s: %w", path, err)
	}
	seen := map[string]bool{}
	for _, rec := range file.Credentials {
		// A repeated ID or name would let one record's revocation miss another.
		if rec.ID == "" || !clientName.MatchString(rec.Name) || len(rec.Verifier) != hex.EncodedLen(sha256.Size) ||
			seen["id:"+rec.ID] || seen["name:"+rec.Name] {
			return nil, fmt.Errorf("read client registry %s: invalid credential %q", path, rec.Name)
		}
		seen["id:"+rec.ID], seen["name:"+rec.Name] = true, true
	}
	r.records = file.Credentials
	return r, nil
}

// Pair creates a credential for a new client name and returns its
// enrollment. The token in it cannot be recovered later. A name is never
// reused, even after revocation, so that an actor stays unambiguous. A
// pending invitation for the name ends.
func (r *Registry) Pair(name string) (Enrollment, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.pair(name)
}

// pair is Pair with r.mu held exclusively.
func (r *Registry) pair(name string) (Enrollment, error) {
	if err := r.checkNewName(name); err != nil {
		return Enrollment{}, err
	}
	var raw [8 + 32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return Enrollment{}, fmt.Errorf("generate credential: %w", err)
	}
	id := hex.EncodeToString(raw[:8])
	secret := base64.RawURLEncoding.EncodeToString(raw[8:])

	next := append(slices.Clone(r.records), record{
		ID:        id,
		Name:      name,
		Verifier:  verifier(secret),
		CreatedAt: time.Now().UTC(),
	})
	if err := r.save(next); err != nil {
		return Enrollment{}, err
	}
	r.records = next
	r.pending = slices.DeleteFunc(r.pending, func(p pendingInvitation) bool { return strings.EqualFold(p.name, name) })
	return Enrollment{Name: name, Token: tokenPrefix + id + "." + secret}, nil
}

// checkNewName reports why no client can be created under name. r.mu is held.
func (r *Registry) checkNewName(name string) error {
	if !clientName.MatchString(name) {
		return ErrInvalidClientName
	}
	for _, rec := range r.records {
		if strings.EqualFold(rec.Name, name) {
			return ErrClientNameUsed
		}
	}
	return nil
}

// List returns every credential, revoked ones included, in pairing order.
func (r *Registry) List() []Credential {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Credential, 0, len(r.records))
	for _, rec := range r.records {
		c := Credential{ID: rec.ID, Name: rec.Name, CreatedAt: rec.CreatedAt}
		if rec.RevokedAt != nil {
			c.RevokedAt = *rec.RevokedAt
		}
		out = append(out, c)
	}
	return out
}

// Revoke revokes the named client's credential. When it returns nil the
// revocation is stored, no command of that credential can be accepted any
// more, and its open requests are cancelled with cause ErrRevoked. It waits
// for commands that are being accepted; those stay accepted. Revoking a
// revoked credential succeeds. On an error nothing changed.
func (r *Registry) Revoke(name string) error {
	r.mu.Lock()
	i := slices.IndexFunc(r.records, func(rec record) bool { return rec.Name == name })
	if i < 0 {
		r.mu.Unlock()
		return fmt.Errorf("%w %q", ErrUnknownClient, name)
	}
	id := r.records[i].ID
	if r.records[i].RevokedAt == nil {
		now := time.Now().UTC()
		next := slices.Clone(r.records)
		next[i].RevokedAt = &now
		if err := r.save(next); err != nil {
			r.mu.Unlock()
			return err
		}
		r.records = next
	}
	r.mu.Unlock()

	// A request that attaches from here on sees the revoked record.
	r.openMu.Lock()
	// Cancelling under openMu makes a concurrent Revoke of the same client
	// wait here, so neither returns before the requests are cancelled.
	for _, cancel := range r.open[id] {
		cancel(ErrRevoked)
	}
	delete(r.open, id)
	r.openMu.Unlock()
	return nil
}

// Authenticate returns the principal a bearer token belongs to. It fails
// with ErrUnauthenticated or ErrRevoked.
func (r *Registry) Authenticate(token string) (Principal, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.authenticate(token)
}

func (r *Registry) authenticate(token string) (Principal, error) {
	rest, ok := strings.CutPrefix(token, tokenPrefix)
	if !ok {
		return Principal{}, ErrUnauthenticated
	}
	id, secret, ok := strings.Cut(rest, ".")
	if !ok {
		return Principal{}, ErrUnauthenticated
	}
	// Hash before the lookup so an unknown ID costs the same as a known one.
	got := verifier(secret)
	i := slices.IndexFunc(r.records, func(rec record) bool { return rec.ID == id })
	if i < 0 {
		return Principal{}, ErrUnauthenticated
	}
	rec := r.records[i]
	if subtle.ConstantTimeCompare([]byte(got), []byte(rec.Verifier)) != 1 {
		return Principal{}, ErrUnauthenticated
	}
	if rec.RevokedAt != nil {
		return Principal{}, ErrRevoked
	}
	return Principal{ID: rec.ID, Name: rec.Name}, nil
}

// attach authenticates a token and returns a context that carries the
// principal and is cancelled with ErrRevoked when the credential is
// revoked. The caller must call release when the request ends.
func (r *Registry) attach(ctx context.Context, token string) (context.Context, func(), error) {
	// Holding mu shared keeps Revoke from committing between the check and
	// the registration.
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, err := r.authenticate(token)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithCancelCause(context.WithValue(ctx, principalKey{}, p))

	r.openMu.Lock()
	r.nextID++
	n := r.nextID
	if r.open[p.ID] == nil {
		r.open[p.ID] = map[uint64]context.CancelCauseFunc{}
	}
	r.open[p.ID][n] = cancel
	r.openMu.Unlock()

	release := func() {
		r.openMu.Lock()
		delete(r.open[p.ID], n)
		if len(r.open[p.ID]) == 0 {
			delete(r.open, p.ID)
		}
		r.openMu.Unlock()
		cancel(nil)
	}
	return ctx, release, nil
}

// Accept runs commit, which must make a command's acceptance final, while
// the request's credential is live. It fails with ErrUnauthenticated when
// ctx carries no principal and with ErrRevoked when the credential is
// revoked; commit does not run in these cases. Otherwise it returns
// commit's error.
//
// Revocation cannot take effect while commit runs: once Revoke returns, no
// commit for that credential starts, and Revoke waits for one that started.
// commit must be short and must not call the Registry.
func (r *Registry) Accept(ctx context.Context, commit func() error) error {
	p, ok := PrincipalFrom(ctx)
	if !ok {
		return ErrUnauthenticated
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	i := slices.IndexFunc(r.records, func(rec record) bool { return rec.ID == p.ID })
	if i < 0 {
		return ErrUnauthenticated
	}
	if r.records[i].RevokedAt != nil {
		return ErrRevoked
	}
	return commit()
}

// save replaces the registry file atomically and durably.
func (r *Registry) save(records []record) error {
	data, err := json.MarshalIndent(registryFile{Credentials: records}, "", "  ")
	if err != nil {
		return fmt.Errorf("store client registry: %w", err)
	}
	if err := writeFileAtomic(r.path, data); err != nil {
		return fmt.Errorf("store client registry: %w", err)
	}
	return nil
}

// writeFileAtomic writes a private file through a synced temporary file.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*") // created with mode 0600
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // a no-op after the rename
	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	// The rename happened, so from here on the write must report success.
	// Syncing the directory is best effort: some filesystems cannot.
	if d, openErr := os.Open(dir); openErr == nil { //nolint:gosec // G304: the directory of the runtime's own file.
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

func verifier(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}
