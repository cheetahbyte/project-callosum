package somatest

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"sync"
)

// Keys stands in for a platform keystore: keys live in this process's memory
// only and are never written anywhere. Tests only.
type Keys struct {
	mu      sync.Mutex
	keys    map[string]crypto.Signer
	deleted []string
}

// Create makes a new P-256 key.
func (k *Keys) Create(context.Context) (string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", err
	}
	ref := "test-key-" + rand.Text()
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.keys == nil {
		k.keys = map[string]crypto.Signer{}
	}
	k.keys[ref] = key
	return ref, nil
}

// Signer opens ref.
func (k *Keys) Signer(ref string) (crypto.Signer, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if s, ok := k.keys[ref]; ok {
		return s, nil
	}
	return nil, errors.New("no such key")
}

// Delete destroys ref.
func (k *Keys) Delete(ref string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if _, ok := k.keys[ref]; ok {
		delete(k.keys, ref)
		k.deleted = append(k.deleted, ref)
	}
	return nil
}

// Count is the number of live keys.
func (k *Keys) Count() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.keys)
}
