//go:build !darwin || !cgo

package platformkeys

import (
	"context"
	"crypto"
)

// Keys is unavailable on this build.
type Keys struct{}

// New fails closed when protected custody is not supported.
func New() (*Keys, error) { return nil, ErrUnavailable }

// Create returns ErrUnavailable because this build cannot create protected keys.
func (*Keys) Create(context.Context) (string, error) { return "", ErrUnavailable }

// Signer returns ErrUnavailable because this build cannot access protected keys.
func (*Keys) Signer(string) (crypto.Signer, error) { return nil, ErrUnavailable }

// Delete returns ErrUnavailable without deleting any key.
func (*Keys) Delete(string) error { return ErrUnavailable }
