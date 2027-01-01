//go:build !darwin || !cgo

package platformkeys

import (
	"context"
	"crypto"
)

type Keys struct{}

func New() (*Keys, error) { return nil, ErrUnavailable }

func (*Keys) Create(context.Context) (string, error) { return "", ErrUnavailable }

func (*Keys) Signer(string) (crypto.Signer, error) { return nil, ErrUnavailable }

func (*Keys) Delete(string) error { return ErrUnavailable }
