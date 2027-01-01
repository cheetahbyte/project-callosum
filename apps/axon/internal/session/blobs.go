package session

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// blobStore names each blob by its content hash, so storing the same data
// twice yields one file.
type blobStore struct {
	dir string
}

func (b *blobStore) Put(data []byte, ext string) (string, error) {
	if ext != "" && !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	sum := sha256.Sum256(data)
	name := hex.EncodeToString(sum[:16]) + ext
	path := b.Path(name)
	if _, err := os.Stat(path); err == nil {
		return name, nil
	}
	if err := os.MkdirAll(b.dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(b.dir, ".tmp-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	// Never replace: a concurrent Put of the same data may have created the
	// name, and a submission may already have synced that file. Replacing it
	// would leave an unsynced inode behind a durable record.
	if err == nil {
		if err = publish(f.Name(), path); errors.Is(err, fs.ErrExist) {
			err = nil
		}
	}
	if err != nil {
		return "", err
	}
	return name, nil
}

func (b *blobStore) Create(ext string) (string, io.WriteCloser, error) {
	if ext != "" && !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	if err := os.MkdirAll(b.dir, 0o700); err != nil {
		return "", nil, err
	}
	var rnd [16]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", nil, err
	}
	name := hex.EncodeToString(rnd[:]) + ext
	f, err := os.OpenFile(b.Path(name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", nil, err
	}
	return name, f, nil
}

func (b *blobStore) Get(name string) ([]byte, error) {
	if name == "" || filepath.Base(name) != name {
		return nil, errors.New("invalid blob name: " + name)
	}
	return os.ReadFile(b.Path(name))
}

func (b *blobStore) Path(name string) string {
	return filepath.Join(b.dir, name)
}
