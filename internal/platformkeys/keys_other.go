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

func (*Keys) Create(context.Context) (string, error) { return "", ErrUnavailable }
func (*Keys) Signer(string) (crypto.Signer, error)   { return nil, ErrUnavailable }
func (*Keys) Delete(string) error                    { return ErrUnavailable }
