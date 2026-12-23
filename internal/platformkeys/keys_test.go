package platformkeys

import (
	"errors"
	"testing"
)

func TestNewFailsClosedWithoutEntitlement(t *testing.T) {
	// A go test binary has no runtime access group. New must reject it
	// before trying to create a key, even on a Mac with a Secure Enclave.
	if keys, err := New(); keys != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatalf("New returned custody without entitlement: %v", err)
	}
}
