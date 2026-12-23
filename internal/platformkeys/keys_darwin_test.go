//go:build darwin && cgo

package platformkeys

import (
	"crypto"
	"testing"
)

func TestSignerRejectsOtherDigestsBeforeAccessingKey(t *testing.T) {
	s := &enclaveSigner{}
	for _, tc := range []struct {
		hash crypto.SignerOpts
		size int
	}{
		{nil, 32}, {crypto.Hash(0), 32}, {crypto.SHA384, 48}, {crypto.SHA256, 31}, {crypto.SHA256, 33},
	} {
		sig, err := s.Sign(nil, make([]byte, tc.size), tc.hash)
		if sig != nil || err == nil || err.Error() != "the Soma runtime key signs only SHA-256 digests" {
			t.Fatalf("Sign accepted invalid hash or digest length: %v, %d", tc.hash, tc.size)
		}
	}
}
